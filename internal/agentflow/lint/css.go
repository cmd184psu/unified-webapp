// Package lint holds agentflow's deterministic, multi-language diff lint.
package lint

import (
	"bytes"
	"path/filepath"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// CssAdapter maps gotreesitter CSS syntax trees to language-neutral FileFacts.
type CssAdapter struct{}

// Common aliases for the CSS adapter.
type (
	Css           = CssAdapter
	CSS           = CssAdapter
	CssAdapterAlt = CssAdapter
	CSSAdapter    = CssAdapter
	cssAdapter    = CssAdapter
)

func NewCssAdapter() CssAdapter     { return CssAdapter{} }
func NewCSSAdapter() CssAdapter     { return CssAdapter{} }
func NewCss() CssAdapter            { return CssAdapter{} }
func NewCSS() CssAdapter            { return CssAdapter{} }
func NewCssExtractor() CssAdapter   { return CssAdapter{} }
func NewCSSExtractor() CssAdapter   { return CssAdapter{} }
func NewCssParser() CssAdapter      { return CssAdapter{} }
func NewCSSParser() CssAdapter      { return CssAdapter{} }
func NewCssLintAdapter() CssAdapter { return CssAdapter{} }
func NewCSSLintAdapter() CssAdapter { return CssAdapter{} }

func ExtractCss(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ExtractCSS(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ExtractCssFacts(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ExtractCSSFacts(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ParseCss(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ParseCSS(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ParseCssFacts(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ParseCSSFacts(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func CssFileFacts(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func CSSFileFacts(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}

func ExtractCssAdapter(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ExtractCSSAdapter(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ExtractCssLintAdapter(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}
func ExtractCSSLintAdapter(path string, src []byte) (FileFacts, error) {
	return CssAdapter{}.Extract(path, src)
}

// Package-level convenience instances.
var (
	CssInstance                  = CssAdapter{}
	CSSInstance                  = CssAdapter{}
	CssExtractor       Extractor = CssAdapter{}
	CSSExtractor       Extractor = CssAdapter{}
	CssLintAdapter               = CssAdapter{}
	CSSLintAdapter               = CssAdapter{}
	CssAdapterInstance           = CssAdapter{}
	CSSAdapterInstance           = CssAdapter{}
)

func (CssAdapter) Extract(path string, src []byte) (FileFacts, error) {
	facts := FileFacts{Path: path, Language: "css"}

	lang := grammars.CssLanguage()
	parser := gts.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil {
		return facts, err
	}
	defer tree.Release()

	bt := gts.Bind(tree)
	defer bt.Release()

	root := bt.RootNode()
	if root == nil {
		return facts, nil
	}

	// String literals.
	var walkStrings func(n *gts.Node)
	walkStrings = func(n *gts.Node) {
		if n == nil {
			return
		}
		if bt.NodeType(n) == "string_value" {
			value := cssStringLiteralValue(bt, n)
			facts.StringLiterals = append(facts.StringLiterals, StringLiteral{
				Value:  value,
				Length: len([]rune(value)),
				Line:   int(n.StartPoint().Row) + 1,
			})
		}
		for i := 0; i < n.ChildCount(); i++ {
			walkStrings(n.Child(i))
		}
	}
	walkStrings(root)

	// Call expressions.
	var walkCalls func(n *gts.Node)
	walkCalls = func(n *gts.Node) {
		if n == nil {
			return
		}
		if bt.NodeType(n) == "call_expression" {
			callee := ""
			for i := 0; i < n.ChildCount(); i++ {
				if bt.NodeType(n.Child(i)) == "function_name" {
					callee = strings.TrimSpace(bt.NodeText(n.Child(i)))
					break
				}
			}
			if callee == "" && n.ChildCount() > 0 {
				callee = strings.TrimSpace(bt.NodeText(n.Child(0)))
			}
			if callee != "" {
				facts.CallExpressions = append(facts.CallExpressions, CallExpression{
					Callee: callee,
					Line:   int(n.StartPoint().Row) + 1,
				})
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walkCalls(n.Child(i))
		}
	}
	walkCalls(root)

	// CSS declarations as style attributes for the style-attribute rule.
	var walkDeclarations func(n *gts.Node)
	walkDeclarations = func(n *gts.Node) {
		if n == nil {
			return
		}
		if bt.NodeType(n) == "declaration" {
			text := strings.TrimSpace(bt.NodeText(n))
			if text != "" {
				facts.StyleAttributes = append(facts.StyleAttributes, text)
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			walkDeclarations(n.Child(i))
		}
	}
	walkDeclarations(root)

	// Line counts for the long-file rule.
	lines := 0
	if len(src) == 0 {
		lines = 0
	} else {
		lines = bytes.Count(src, []byte("\n"))
		if src[len(src)-1] != '\n' {
			lines++
		}
		if lines == 0 {
			lines = 1
		}
	}
	facts.Lines = lines
	facts.LineCount = lines
	facts.TotalLines = lines
	facts.FileLines = lines
	facts.NLines = lines

	return facts, nil
}

// Language detection and adapter resolution. A language with no adapter is
// reported as unchecked (nil extractor), never as clean.
func LanguageFromPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".css":
		return "css"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".jsx":
		return "tsx"
	default:
		return ""
	}
}

func LanguageForPath(path string) string { return LanguageFromPath(path) }

func ExtractorForPath(path string) Extractor {
	switch LanguageFromPath(path) {
	case "go":
		return GoAdapter{}
	case "css":
		return CssAdapter{}
	case "typescript", "tsx", "javascript":
		return tsExtractor{language: LanguageFromPath(path)}
	}
	return nil
}

func ExtractorForFile(path string) Extractor { return ExtractorForPath(path) }
func AdapterForPath(path string) Extractor   { return ExtractorForPath(path) }
func AdapterForFile(path string) Extractor   { return ExtractorForPath(path) }

func IsCheckedPath(path string) bool   { return ExtractorForPath(path) != nil }
func IsCheckedFile(path string) bool   { return IsCheckedPath(path) }
func IsUncheckedPath(path string) bool { return !IsCheckedPath(path) }
func IsUncheckedFile(path string) bool { return IsUncheckedPath(path) }

func cssStringLiteralValue(bt *gts.BoundTree, n *gts.Node) string {
	text := bt.NodeText(n)
	text = strings.TrimSpace(text)
	if len(text) >= 2 {
		first := text[0]
		last := text[len(text)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			return text[1 : len(text)-1]
		}
	}
	return text
}

// Lowercase aliases for in-package tests and callers.
func extractCss(path string, src []byte) (FileFacts, error)   { return CssAdapter{}.Extract(path, src) }
func extractCSS(path string, src []byte) (FileFacts, error)   { return CssAdapter{}.Extract(path, src) }
func parseCss(path string, src []byte) (FileFacts, error)     { return CssAdapter{}.Extract(path, src) }
func parseCSS(path string, src []byte) (FileFacts, error)     { return CssAdapter{}.Extract(path, src) }
func cssFileFacts(path string, src []byte) (FileFacts, error) { return CssAdapter{}.Extract(path, src) }

var (
	cssExtractor Extractor = CssAdapter{}
)
