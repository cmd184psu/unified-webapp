package lint

import (
	"bytes"
	"slices"
	"strings"
)

// bindingRules are the rules of prompts/standards.md that this checker can tell for certain. New code has to follow them
// (S2). What the other rules find is a guess and stays a note.
var bindingRules = []string{"long-function", ruleClosure, "variadic-any-params", "nested-ternary", "reduce", "alert-confirm-prompt",
	"checkbox", "style-attribute"}

// ruleClosure is a function without a name, written inside other code. The owner allows none, ever: not a
// short one, and not in a test (S1).
const ruleClosure = "closure"

// Added are the violations of binding rules that a change brings into a file. Both versions are read whole: a piece of a
// file cannot be told apart from other code. before is empty for a new file. What was there already is not held against
// the change.
func Added(file string, before, after []byte) []Violation {
	if Generated(after) {
		return nil
	}
	now, old := binding(file, after), binding(file, before)
	var out []Violation
	for _, rule := range bindingRules {
		fresh, had := ofRule(now, rule), ofRule(old, rule)
		if len(fresh) <= len(had) {
			continue
		}
		known := lineTexts(before, had)
		for _, v := range fresh {
			text := lineText(after, v.Line)
			if i := slices.Index(known, text); i >= 0 {
				known = slices.Delete(known, i, i+1)
				continue
			}
			out = append(out, v)
		}
	}
	return out
}

func binding(file string, src []byte) []Violation {
	extractor := ExtractorForPath(file)
	if extractor == nil || len(src) == 0 {
		return nil
	}
	facts, err := extractor.Extract(file, src)
	if err != nil {
		return nil // the check for syntax says so
	}
	return append(Lint(facts), closures(file, facts)...)
}

func closures(file string, facts FileFacts) []Violation {
	var out []Violation
	for _, c := range facts.Closures {
		out = append(out, Violation{Path: file, File: file, Line: c.StartLine, Rule: ruleClosure,
			Message: "a function without a name; give it one and pass in what it needs"})
	}
	return out
}

// IsBinding says whether Added looks for the rule, so that nothing is said twice.
func IsBinding(rule string) bool {
	return slices.Contains(bindingRules, rule) || rule == "long-closure" || rule == "closure-as-argument" || rule == "1000-line-file"
}

func ofRule(violations []Violation, rule string) []Violation {
	var out []Violation
	for _, v := range violations {
		if v.Rule == rule {
			out = append(out, v)
		}
	}
	return out
}

func lineTexts(src []byte, violations []Violation) []string {
	var out []string
	for _, v := range violations {
		out = append(out, lineText(src, v.Line))
	}
	return out
}

func lineText(src []byte, line int) string {
	lines := bytes.Split(src, []byte("\n"))
	if line < 1 || line > len(lines) {
		return ""
	}
	return strings.TrimSpace(string(lines[line-1]))
}
