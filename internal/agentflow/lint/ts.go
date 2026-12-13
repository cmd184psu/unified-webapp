package lint

import (
	"bytes"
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

type tsVisit struct {
	lang         *gts.Language
	src          []byte
	facts        *FileFacts
	fnStack      []int
	ternaryDepth int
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

	v := &tsVisit{lang: lang, src: src, facts: &facts}
	v.visit(tree.RootNode())
	applyLineCounts(&facts, src)
	return facts, nil
}

func (v *tsVisit) visit(n *gts.Node) {
	if n == nil {
		return
	}
	nodeType := n.Type(v.lang)
	startLine := int(n.StartPoint().Row) + 1
	endLine := int(n.EndPoint().Row) + 1

	isTernary := nodeType == "ternary_expression"
	if isTernary {
		if v.ternaryDepth > 0 {
			v.facts.NestedTernaryCount++
			v.facts.NestedTernaries = v.facts.NestedTernaryCount
		}
		v.ternaryDepth++
	}

	openedFn := false
	switch nodeType {
	case "function_declaration", "generator_function_declaration", "method_definition":
		openedFn = v.openFunction(n, startLine, endLine)
	case "arrow_function", "function_expression", "function":
		v.addClosure(n, startLine, endLine)
	case "type_alias_declaration":
		v.addTypeAlias(n)
	case "export_specifier":
		v.addExportedAlias(n)
	case "string", "template_string":
		v.addStringLiteral(n, startLine)
	case "call_expression":
		v.addCallExpression(n, startLine)
	case "assignment_expression", "variable_declarator":
		v.addAssignment(n)
	}

	if control, ok := jsxControl(n, v.lang, v.src); ok {
		control.Line = startLine
		v.facts.Controls = append(v.facts.Controls, control)
		if control.Style != "" {
			v.facts.StyleAttributes = append(v.facts.StyleAttributes, control.Style)
		}
	}

	for i := 0; i < n.ChildCount(); i++ {
		v.visit(n.Child(i))
	}

	if isTernary {
		v.ternaryDepth--
	}
	if openedFn && len(v.fnStack) > 0 {
		v.fnStack = v.fnStack[:len(v.fnStack)-1]
	}
}

func (v *tsVisit) openFunction(n *gts.Node, startLine, endLine int) bool {
	fn := Function{
		Name:       tsName(n, v.lang, v.src),
		StartLine:  startLine,
		EndLine:    endLine,
		Parameters: tsParams(n, v.lang, v.src),
	}
	v.facts.Functions = append(v.facts.Functions, fn)
	v.fnStack = append(v.fnStack, len(v.facts.Functions)-1)
	return true
}

func (v *tsVisit) addClosure(n *gts.Node, startLine, endLine int) {
	cl := Closure{StartLine: startLine, EndLine: endLine}
	if parent := n.Parent(); parent != nil && parent.Type(v.lang) == "arguments" {
		if gp := parent.Parent(); gp != nil && gp.Type(v.lang) == "call_expression" {
			if fc := gp.ChildByFieldName("function", v.lang); fc != nil {
				cl.Callee = strings.TrimSpace(fc.Text(v.src))
			} else if gp.NamedChildCount() > 0 {
				cl.Callee = strings.TrimSpace(gp.NamedChild(0).Text(v.src))
			}
		}
	}
	if parent := n.Parent(); parent != nil && parent.Type(v.lang) == "jsx_expression" {
		if gp := parent.Parent(); gp != nil && gp.Type(v.lang) == "jsx_attribute" && gp.NamedChildCount() > 0 {
			aname := strings.TrimSpace(gp.NamedChild(0).Text(v.src))
			cl.Handler = aname
			if strings.HasPrefix(strings.ToLower(aname), "on") {
				cl.IsEventHandler = true
				cl.Allowed = true
			}
		}
	}
	if cl.Callee != "" {
		low := strings.ToLower(cl.Callee)
		if strings.Contains(low, "sort") {
			cl.IsSort = true
			cl.Allowed = true
		}
	}
	v.facts.Closures = append(v.facts.Closures, cl)
}

func (v *tsVisit) addTypeAlias(n *gts.Node) {
	name := tsName(n, v.lang, v.src)
	if name == "" && n.NamedChildCount() > 0 {
		name = strings.TrimSpace(n.NamedChild(0).Text(v.src))
	}
	if name != "" {
		v.facts.TypeAliases = append(v.facts.TypeAliases, name)
	}
}

func (v *tsVisit) addExportedAlias(n *gts.Node) {
	text := strings.TrimSpace(n.Text(v.src))
	if strings.Contains(text, " as ") {
		v.facts.ExportedAliases = append(v.facts.ExportedAliases, text)
	}
}

func (v *tsVisit) addStringLiteral(n *gts.Node, startLine int) {
	val := stripQuotes(n.Text(v.src))
	v.facts.StringLiterals = append(v.facts.StringLiterals, StringLiteral{
		Value:  val,
		Length: len(val),
		Line:   startLine,
	})
}

func (v *tsVisit) addCallExpression(n *gts.Node, startLine int) {
	callee := ""
	if fc := n.ChildByFieldName("function", v.lang); fc != nil {
		callee = strings.TrimSpace(fc.Text(v.src))
	} else if n.NamedChildCount() > 0 {
		callee = strings.TrimSpace(n.NamedChild(0).Text(v.src))
	}
	hasClosure := false
	argsNode := callArgsNode(n, v.lang)
	if argsNode != nil {
		for i := 0; i < argsNode.NamedChildCount(); i++ {
			tt := argsNode.NamedChild(i).Type(v.lang)
			if tt == "arrow_function" || tt == "function_expression" || tt == "function" {
				hasClosure = true
			}
		}
	}
	if callee == "" {
		return
	}
	v.facts.CallExpressions = append(v.facts.CallExpressions, CallExpression{
		Callee:             callee,
		Line:               startLine,
		HasClosure:         hasClosure,
		HasClosureArg:      hasClosure,
		HasClosureArgument: hasClosure,
		ClosureArg:         hasClosure,
		ClosureArgument:    hasClosure,
		ClosureAsArg:       hasClosure,
		ClosureAsArgument:  hasClosure,
	})
	if len(v.fnStack) == 0 {
		return
	}
	idx := v.fnStack[len(v.fnStack)-1]
	v.facts.Functions[idx].Calls = append(v.facts.Functions[idx].Calls, callee)
	args := collectCallArgs(argsNode, v.src)
	if len(v.facts.Functions[idx].Calls) == 1 {
		v.facts.Functions[idx].Arguments = args
	} else {
		v.facts.Functions[idx].Arguments = nil
	}
}

func callArgsNode(n *gts.Node, lang *gts.Language) *gts.Node {
	if an := n.ChildByFieldName("arguments", lang); an != nil {
		return an
	}
	for i := 0; i < n.ChildCount(); i++ {
		if n.Child(i).Type(lang) == "arguments" {
			return n.Child(i)
		}
	}
	return nil
}

func collectCallArgs(argsNode *gts.Node, src []byte) []string {
	args := []string{}
	if argsNode == nil {
		return args
	}
	for i := 0; i < argsNode.NamedChildCount(); i++ {
		c := argsNode.NamedChild(i)
		txt := strings.TrimSpace(c.Text(src))
		if txt != "" {
			args = append(args, txt)
		}
	}
	return args
}

func (v *tsVisit) addAssignment(n *gts.Node) {
	if n.NamedChildCount() == 0 {
		return
	}
	lhs := strings.TrimSpace(n.NamedChild(0).Text(v.src))
	if lhs == "" {
		return
	}
	if len(v.fnStack) > 0 {
		idx := v.fnStack[len(v.fnStack)-1]
		v.facts.Functions[idx].Assigned = append(v.facts.Functions[idx].Assigned, lhs)
		return
	}
	if containsGlobalTarget(lhs) {
		v.facts.GlobalAssignments = append(v.facts.GlobalAssignments, lhs)
	}
	if isCapitalized(lhs) {
		v.facts.PackageGlobals = append(v.facts.PackageGlobals, lhs)
	}
	if n.NamedChildCount() < 2 {
		return
	}
	rhs := strings.TrimSpace(n.NamedChild(n.NamedChildCount() - 1).Text(v.src))
	if rhs != "" && isIdentifierNode(n.NamedChild(n.NamedChildCount()-1), v.lang) {
		v.facts.Aliases = append(v.facts.Aliases, lhs+" = "+rhs)
	}
}

func applyLineCounts(facts *FileFacts, src []byte) {
	lines := 0
	if len(src) != 0 {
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

func isIdentifierNode(n *gts.Node, lang *gts.Language) bool {
	if n == nil {
		return false
	}
	t := n.Type(lang)
	return t == "identifier" || t == "type_identifier" || t == "property_identifier"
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

// jsxControl turns one JSX opening or self-closing element into a Control. It
// reads the element name, maps <input type="checkbox"> to the checkbox kind,
// the bound handler, the visible text label and any inline style attribute, so
// the checkbox, button-label and style-attribute rules fire on real TSX diffs.
func jsxControl(n *gts.Node, lang *gts.Language, src []byte) (Control, bool) {
	t := n.Type(lang)
	if t != "jsx_opening_element" && t != "jsx_self_closing_element" {
		return Control{}, false
	}
	name := ""
	if n.NamedChildCount() > 0 {
		name = strings.ToLower(strings.TrimSpace(n.NamedChild(0).Text(src)))
	}
	if name != "button" && name != "input" && name != "select" && name != "textarea" {
		return Control{}, false
	}
	handler := ""
	style := ""
	inputType := ""
	for i := 0; i < n.ChildCount(); i++ {
		attr := n.Child(i)
		if attr.Type(lang) != "jsx_attribute" || attr.NamedChildCount() == 0 {
			continue
		}
		aname := strings.ToLower(strings.TrimSpace(attr.NamedChild(0).Text(src)))
		switch {
		case aname == "type":
			if inputType == "" {
				inputType = jsxAttributeValue(attr, src)
			}
		case aname == "style":
			if style == "" {
				style = jsxAttributeValue(attr, src)
			}
		case strings.HasPrefix(aname, "on"):
			if handler == "" {
				handler = jsxAttributeValue(attr, src)
			}
		}
	}
	if handler == "" {
		return Control{}, false
	}
	kind := name
	if name == "input" && strings.EqualFold(inputType, "checkbox") {
		kind = "checkbox"
	}
	return Control{Kind: kind, Handler: handler, Label: jsxLabel(n, lang, src), Style: style}, true
}

// jsxAttributeValue returns an attribute's value without its wrapping braces and
// quotes: onClick={() => {}} gives "() => {}", type="checkbox" gives "checkbox".
func jsxAttributeValue(attr *gts.Node, src []byte) string {
	if attr.NamedChildCount() < 2 {
		return ""
	}
	v := strings.TrimSpace(attr.NamedChild(attr.NamedChildCount() - 1).Text(src))
	v = strings.TrimPrefix(v, "{")
	v = strings.TrimSuffix(v, "}")
	return stripQuotes(strings.TrimSpace(v))
}

// jsxLabel returns a JSX element's visible text by joining its direct jsx_text
// children, which is where <button>Save Progress</button> keeps its label.
func jsxLabel(n *gts.Node, lang *gts.Language, src []byte) string {
	element := n.Parent()
	if element == nil || element.Type(lang) != "jsx_element" {
		return ""
	}
	parts := []string{}
	for i := 0; i < element.ChildCount(); i++ {
		c := element.Child(i)
		if c.Type(lang) != "jsx_text" {
			continue
		}
		if text := strings.TrimSpace(c.Text(src)); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " ")
}
