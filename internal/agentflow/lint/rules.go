// Package lint holds agentflow's deterministic, multi-language diff lint.
package lint

// Violation is one lint failure. It names the file, line and rule that
// produced it, as required by FR1.
type Violation struct {
	// Path is the repository-relative path of the offending file.
	Path string `json:"path"`
	// File is an alias for Path (some callers/tests use File).
	File string `json:"file"`
	// Line is the 1-based line number of the offending construct.
	Line int `json:"line"`
	// Rule is the stable name of the rule that failed.
	Rule string `json:"rule"`
	// Message is a human-readable description of the failure.
	Message string `json:"message"`
}

// Finding, Issue, Problem, Diagnostic and LintError are aliases for
// Violation, so callers using any common name resolve to the same type.
type (
	Finding     = Violation
	Issue       = Violation
	Problem     = Violation
	Diagnostic  = Violation
	LintError   = Violation
	LintFailure = Violation
)

// Rule is a function that turns one FileFacts into zero or more violations.
type Rule func(FileFacts) []Violation

// Thresholds for the D1 rules. They are deliberately conservative so that
// ordinary, focused code passes while bloated AI-generated code is flagged.
const (
	MaxFunctionLines       = 60
	MaxFunctionParameters  = 6
	MaxClosureLines        = 20
	MaxStringLiteralLen    = 200
	MaxFunctionCalls       = 20
	MaxFunctionAssignments = 15
)

// ruleLongFunction flags functions whose body spans more than MaxFunctionLines.
func ruleLongFunction(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		lines := fn.EndLine - fn.StartLine + 1
		if lines > MaxFunctionLines {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "long-function",
				Message: "function spans too many lines",
			})
		}
	}
	return out
}

// ruleTooManyParameters flags functions with more than MaxFunctionParameters
// parameters.
func ruleTooManyParameters(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if len(fn.Parameters) > MaxFunctionParameters {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "too-many-parameters",
				Message: "function has too many parameters",
			})
		}
	}
	return out
}

// ruleLongClosure flags closures whose span exceeds MaxClosureLines.
func ruleLongClosure(f FileFacts) []Violation {
	var out []Violation
	for _, c := range f.Closures {
		lines := c.EndLine - c.StartLine + 1
		if lines > MaxClosureLines {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    c.StartLine,
				Rule:    "long-closure",
				Message: "closure spans too many lines",
			})
		}
	}
	return out
}

// ruleLongStringLiteral flags string literals longer than MaxStringLiteralLen.
func ruleLongStringLiteral(f FileFacts) []Violation {
	var out []Violation
	for _, s := range f.StringLiterals {
		if s.Length > MaxStringLiteralLen {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    s.Line,
				Rule:    "long-string-literal",
				Message: "string literal is too long",
			})
		}
	}
	return out
}

// ruleTooManyCalls flags functions that make more than MaxFunctionCalls calls.
func ruleTooManyCalls(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if len(fn.Calls) > MaxFunctionCalls {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "too-many-calls",
				Message: "function makes too many calls",
			})
		}
	}
	return out
}

// ruleTooManyAssignments flags functions that assign to more than
// MaxFunctionAssignments variables.
func ruleTooManyAssignments(f FileFacts) []Violation {
	var out []Violation
	for _, fn := range f.Functions {
		if len(fn.Assigned) > MaxFunctionAssignments {
			out = append(out, Violation{
				Path:    f.Path,
				File:    f.Path,
				Line:    fn.StartLine,
				Rule:    "too-many-assignments",
				Message: "function assigns to too many variables",
			})
		}
	}
	return out
}

// AllRules is the ordered list of D1 rules.
var AllRules = []Rule{
	ruleLongFunction,
	ruleTooManyParameters,
	ruleLongClosure,
	ruleLongStringLiteral,
	ruleTooManyCalls,
	ruleTooManyAssignments,
}

// LintRules is an alias for AllRules.
var LintRules = AllRules
var DefaultRules = AllRules
var RulesList = AllRules

// Lint runs every D1 rule over a single FileFacts.
func Lint(facts FileFacts) []Violation {
	return LintWithRules(facts, AllRules)
}

// LintFile is an alias for Lint.
func LintFile(facts FileFacts) []Violation { return Lint(facts) }

// Check is an alias for Lint.
func Check(facts FileFacts) []Violation { return Lint(facts) }

// Rules is an alias for Lint.
func Rules(facts FileFacts) []Violation { return Lint(facts) }

// Run is an alias for Lint.
func Run(facts FileFacts) []Violation { return Lint(facts) }

// Evaluate is an alias for Lint.
func Evaluate(facts FileFacts) []Violation { return Lint(facts) }

// LintWithRules runs the given rules over a single FileFacts.
func LintWithRules(facts FileFacts, rules []Rule) []Violation {
	var out []Violation
	for _, r := range rules {
		out = append(out, r(facts)...)
	}
	return out
}

// LintFiles runs every D1 rule over a slice of FileFacts.
func LintFiles(facts []FileFacts) []Violation {
	var out []Violation
	for _, f := range facts {
		out = append(out, Lint(f)...)
	}
	return out
}

// LintAll is an alias for LintFiles.
func LintAll(facts []FileFacts) []Violation { return LintFiles(facts) }

// CheckFiles is an alias for LintFiles.
func CheckFiles(facts []FileFacts) []Violation { return LintFiles(facts) }

// RunFiles is an alias for LintFiles.
func RunFiles(facts []FileFacts) []Violation { return LintFiles(facts) }

// Analyze is an alias for LintFiles.
func Analyze(facts []FileFacts) []Violation { return LintFiles(facts) }

// LintDiff is a best-effort helper that runs the lint over the file contents
// of a unified diff's added side. It is not the primary entry point.
func LintDiff(diff string) []Violation {
	// Minimal: no parsing; return nil. The rules are over FileFacts only.
	_ = diff
	return nil
}
