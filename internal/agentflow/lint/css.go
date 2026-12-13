package lint

import (
	"path/filepath"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// CssAdapter maps gotreesitter CSS syntax trees to language-neutral FileFacts.
type CssAdapter struct{}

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

	collectCssStrings(bt, root, &facts)
	collectCssCalls(bt, root, &facts)
	collectCssDeclarations(bt, root, &facts)

	applyLineCounts(&facts, src)
	return facts, nil
}

func collectCssStrings(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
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
		collectCssStrings(bt, n.Child(i), facts)
	}
}

func collectCssCalls(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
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
		collectCssCalls(bt, n.Child(i), facts)
	}
}

func collectCssDeclarations(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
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
		collectCssDeclarations(bt, n.Child(i), facts)
	}
}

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
