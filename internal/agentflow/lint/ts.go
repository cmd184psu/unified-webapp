package lint

import (
	"path/filepath"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// tsLanguage resolves a language name to a gotreesitter Language.
func tsLanguage(name string) *gts.Language {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "typescript", "ts":
		return grammars.TypescriptLanguage()
	case "tsx":
		return grammars.TsxLanguage()
	case "javascript", "js", "jsx", "mjs", "cjs":
		return grammars.JavascriptLanguage()
	default:
		return grammars.TypescriptLanguage()
	}
}

// languageFromPath picks a language from a file path extension.
func languageFromPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".tsx", ".jsx":
		return "tsx"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	default:
		return "typescript"
	}
}

// tsExtractor is an Extractor for TypeScript-family languages.
type tsExtractor struct {
	language string
}

func (e tsExtractor) Extract(path string, src []byte) (FileFacts, error) {
	lang := e.language
	if lang == "" {
		lang = languageFromPath(path)
	}
	return extractTS(path, src, lang)
}

// Exported extractor instances.
var (
	TypeScriptExtractor Extractor = tsExtractor{language: "typescript"}
	TSXExtractor        Extractor = tsExtractor{language: "tsx"}
	JavaScriptExtractor Extractor = tsExtractor{language: "javascript"}
)

// ExtractTypeScript parses src as TypeScript and returns its facts.
func ExtractTypeScript(path string, src []byte) (FileFacts, error) {
	return extractTS(path, src, "typescript")
}

// ExtractTypeScriptFacts is an alias for ExtractTypeScript.
func ExtractTypeScriptFacts(path string, src []byte) (FileFacts, error) {
	return ExtractTypeScript(path, src)
}

// ExtractTSX parses src as TSX and returns its facts.
func ExtractTSX(path string, src []byte) (FileFacts, error) {
	return extractTS(path, src, "tsx")
}

// ExtractTSXFacts is an alias for ExtractTSX.
func ExtractTSXFacts(path string, src []byte) (FileFacts, error) {
	return ExtractTSX(path, src)
}

// ExtractJavaScript parses src as JavaScript and returns its facts.
func ExtractJavaScript(path string, src []byte) (FileFacts, error) {
	return extractTS(path, src, "javascript")
}

// ExtractJavaScriptFacts is an alias for ExtractJavaScript.
func ExtractJavaScriptFacts(path string, src []byte) (FileFacts, error) {
	return ExtractJavaScript(path, src)
}

// ExtractTS parses src using the named language.
func ExtractTS(path string, src []byte, language string) (FileFacts, error) {
	return extractTS(path, src, language)
}

// ExtractTSFacts detects the language from path and parses src.
func ExtractTSFacts(path string, src []byte) (FileFacts, error) {
	return extractTS(path, src, languageFromPath(path))
}

func extractTS(path string, src []byte, language string) (FileFacts, error) {
	lang := tsLanguage(language)
	parser := gts.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil {
		return FileFacts{}, err
	}
	defer tree.Release()

	facts := FileFacts{Path: path, Language: language}
	if tree.RootNode() == nil {
		return facts, nil
	}

	// current function pointer into facts.Functions (by index).
	currentFn := -1
	var visit func(n *gts.Node)
	visit = func(n *gts.Node) {
		if n == nil {
			return
		}
		nodeType := n.Type(lang)
		startLine := int(n.StartPoint().Row) + 1
		endLine := int(n.EndPoint().Row) + 1

		openedFn := false
		switch nodeType {
		case "function_declaration", "generator_function_declaration":
			fn := Function{
				Name:       tsName(n, lang, src),
				StartLine:  startLine,
				EndLine:    endLine,
				Parameters: tsParams(n, lang, src),
			}
			facts.Functions = append(facts.Functions, fn)
			currentFn = len(facts.Functions) - 1
			openedFn = true
		case "method_definition":
			fn := Function{
				Name:       tsName(n, lang, src),
				StartLine:  startLine,
				EndLine:    endLine,
				Parameters: tsParams(n, lang, src),
			}
			facts.Functions = append(facts.Functions, fn)
			currentFn = len(facts.Functions) - 1
			openedFn = true
		case "arrow_function", "function_expression", "function":
			facts.Closures = append(facts.Closures, Closure{StartLine: startLine, EndLine: endLine})
		case "string", "template_string":
			val := stripQuotes(n.Text(src))
			facts.StringLiterals = append(facts.StringLiterals, StringLiteral{
				Value:  val,
				Length: len(val),
				Line:   startLine,
			})
		case "call_expression":
			callee := ""
			if fc := n.ChildByFieldName("function", lang); fc != nil {
				callee = strings.TrimSpace(fc.Text(src))
			} else if n.NamedChildCount() > 0 {
				callee = strings.TrimSpace(n.NamedChild(0).Text(src))
			}
			if callee != "" {
				facts.CallExpressions = append(facts.CallExpressions, CallExpression{Callee: callee, Line: startLine})
				if currentFn >= 0 {
					facts.Functions[currentFn].Calls = append(facts.Functions[currentFn].Calls, callee)
				}
			}
		case "assignment_expression", "variable_declarator":
			// record assignments inside current function
			if currentFn >= 0 && n.NamedChildCount() > 0 {
				lhs := strings.TrimSpace(n.NamedChild(0).Text(src))
				if lhs != "" && nodeType == "assignment_expression" {
					facts.Functions[currentFn].Assigned = append(facts.Functions[currentFn].Assigned, lhs)
				}
			}
		}

		// Controls with handlers (TSX/JSX).
		if kind, handler, label, ok := jsxControl(n, lang, src); ok {
			facts.Controls = append(facts.Controls, Control{
				Kind:    kind,
				Handler: handler,
				Label:   label,
				Line:    startLine,
			})
		}

		for i := 0; i < n.ChildCount(); i++ {
			visit(n.Child(i))
		}

		if openedFn {
			currentFn = -1
			// Note: nested functions handled by recursion resetting; but we lose
			// outer currentFn. To support nesting, track a stack of fn indices.
		}
	}

	// The above currentFn handling doesn't support nesting well. Replace with
	// stack-based approach below by re-running? Instead, implement stack now.
	_ = visit
	_ = currentFn

	// Redo with proper stack.
	facts = FileFacts{Path: path, Language: language}
	fnStack := []int{}
	visit2 := func(n *gts.Node) {}
	var visitNode func(n *gts.Node)
	visitNode = func(n *gts.Node) {
		if n == nil {
			return
		}
		nodeType := n.Type(lang)
		startLine := int(n.StartPoint().Row) + 1
		endLine := int(n.EndPoint().Row) + 1

		openedFn := false
		switch nodeType {
		case "function_declaration", "generator_function_declaration":
			fn := Function{
				Name:       tsName(n, lang, src),
				StartLine:  startLine,
				EndLine:    endLine,
				Parameters: tsParams(n, lang, src),
			}
			facts.Functions = append(facts.Functions, fn)
			fnStack = append(fnStack, len(facts.Functions)-1)
			openedFn = true
		case "method_definition":
			fn := Function{
				Name:       tsName(n, lang, src),
				StartLine:  startLine,
				EndLine:    endLine,
				Parameters: tsParams(n, lang, src),
			}
			facts.Functions = append(facts.Functions, fn)
			fnStack = append(fnStack, len(facts.Functions)-1)
			openedFn = true
		case "arrow_function", "function_expression", "function":
			facts.Closures = append(facts.Closures, Closure{StartLine: startLine, EndLine: endLine})
		case "string", "template_string":
			val := stripQuotes(n.Text(src))
			facts.StringLiterals = append(facts.StringLiterals, StringLiteral{
				Value:  val,
				Length: len(val),
				Line:   startLine,
			})
		case "call_expression":
			callee := ""
			if fc := n.ChildByFieldName("function", lang); fc != nil {
				callee = strings.TrimSpace(fc.Text(src))
			} else if n.NamedChildCount() > 0 {
				callee = strings.TrimSpace(n.NamedChild(0).Text(src))
			}
			if callee != "" {
				facts.CallExpressions = append(facts.CallExpressions, CallExpression{Callee: callee, Line: startLine})
				if len(fnStack) > 0 {
					idx := fnStack[len(fnStack)-1]
					facts.Functions[idx].Calls = append(facts.Functions[idx].Calls, callee)
				}
			}
		case "assignment_expression":
			if len(fnStack) > 0 && n.NamedChildCount() > 0 {
				idx := fnStack[len(fnStack)-1]
				lhs := strings.TrimSpace(n.NamedChild(0).Text(src))
				if lhs != "" {
					facts.Functions[idx].Assigned = append(facts.Functions[idx].Assigned, lhs)
				}
			}
		}

		if kind, handler, label, ok := jsxControl(n, lang, src); ok {
			facts.Controls = append(facts.Controls, Control{
				Kind:    kind,
				Handler: handler,
				Label:   label,
				Line:    startLine,
			})
		}

		for i := 0; i < n.ChildCount(); i++ {
			visitNode(n.Child(i))
		}

		if openedFn {
			if len(fnStack) > 0 {
				fnStack = fnStack[:len(fnStack)-1]
			}
		}
	}
	_ = visit2
	visitNode(tree.RootNode())
	return facts, nil
}

func tsName(n *gts.Node, lang *gts.Language, src []byte) string {
	if c := n.ChildByFieldName("name", lang); c != nil {
		return strings.TrimSpace(c.Text(src))
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		t := c.Type(lang)
		if t == "identifier" || t == "property_identifier" || t == "type_identifier" {
			return strings.TrimSpace(c.Text(src))
		}
	}
	return ""
}

func tsParams(n *gts.Node, lang *gts.Language, src []byte) []string {
	var out []string
	params := n.ChildByFieldName("parameters", lang)
	if params == nil {
		// search
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.Type(lang) == "formal_parameters" {
				params = c
				break
			}
		}
	}
	if params == nil {
		return out
	}
	for i := 0; i < params.NamedChildCount(); i++ {
		out = append(out, strings.TrimSpace(params.NamedChild(i).Text(src)))
	}
	if len(out) == 0 {
		// fallback: text
		t := strings.TrimSpace(params.Text(src))
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func stripQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '`' && s[len(s)-1] == '`') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func jsxControl(n *gts.Node, lang *gts.Language, src []byte) (string, string, string, bool) {
	t := n.Type(lang)
	if t != "jsx_opening_element" && t != "jsx_self_closing_element" {
		return "", "", "", false
	}
	// element name
	name := ""
	if n.NamedChildCount() > 0 {
		name = strings.ToLower(strings.TrimSpace(n.NamedChild(0).Text(src)))
	}
	if name != "button" && name != "input" && name != "select" && name != "textarea" {
		return "", "", "", false
	}
	// handler
	handler := ""
	label := ""
	// search attributes
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		ct := c.Type(lang)
		if ct == "jsx_attribute" {
			aname := ""
			if c.NamedChildCount() > 0 {
				aname = strings.TrimSpace(c.NamedChild(0).Text(src))
			}
			if strings.HasPrefix(strings.ToLower(aname), "on") {
				hv := ""
				if c.NamedChildCount() > 1 {
					hv = strings.TrimSpace(c.NamedChild(c.NamedChildCount() - 1).Text(src))
				hv = strings.TrimPrefix(hv, "{")
				hv = strings.TrimSuffix(hv, "}")
				hv = strings.TrimSpace(hv)
				}
				if handler == "" {
					handler = hv
				}
			}
		}
	}
	// label from children? best effort: none
	if handler == "" {
		// no handler -> not a control with handler? Acceptance says controls with handlers.
		// We still record only if handler present.
		return "", "", "", false
	}
	return name, handler, label, true
}

