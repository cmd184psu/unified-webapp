package lint

import (
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// GoAdapter maps gotreesitter Go syntax trees to language-neutral FileFacts.
type GoAdapter struct{}

func (GoAdapter) Extract(path string, src []byte) (FileFacts, error) {
	facts := FileFacts{Path: path, Language: "go"}

	lang := grammars.GoLanguage()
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

	collectGoFunctions(bt, root, &facts)
	collectGoClosures(bt, root, &facts)
	collectGoStrings(bt, root, &facts)
	collectGoCalls(bt, root, &facts)
	attachGoCallsAndAssignments(bt, root, facts.Functions)

	applyLineCounts(&facts, src)
	return facts, nil
}

func collectGoFunctions(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
	if n == nil {
		return
	}
	switch bt.NodeType(n) {
	case "function_declaration", "method_declaration":
		fn := extractGoFunction(bt, n)
		facts.Functions = append(facts.Functions, fn)
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectGoFunctions(bt, n.Child(i), facts)
	}
}

func collectGoClosures(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
	if n == nil {
		return
	}
	if bt.NodeType(n) == "func_literal" {
		cl := Closure{
			StartLine: int(n.StartPoint().Row) + 1,
			EndLine:   int(n.EndPoint().Row) + 1,
		}
		if parent := n.Parent(); parent != nil && bt.NodeType(parent) == "argument_list" {
			if gp := parent.Parent(); gp != nil && bt.NodeType(gp) == "call_expression" && gp.ChildCount() > 0 {
				cl.Callee = strings.TrimSpace(bt.NodeText(gp.Child(0)))
			}
		}
		facts.Closures = append(facts.Closures, cl)
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectGoClosures(bt, n.Child(i), facts)
	}
}

func collectGoStrings(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
	if n == nil {
		return
	}
	t := bt.NodeType(n)
	if t == "interpreted_string_literal" || t == "raw_string_literal" {
		value := goStringLiteralValue(bt, n)
		facts.StringLiterals = append(facts.StringLiterals, StringLiteral{
			Value:  value,
			Length: len([]rune(value)),
			Line:   int(n.StartPoint().Row) + 1,
		})
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectGoStrings(bt, n.Child(i), facts)
	}
}

func collectGoCalls(bt *gts.BoundTree, n *gts.Node, facts *FileFacts) {
	if n == nil {
		return
	}
	if bt.NodeType(n) == "call_expression" {
		callee := ""
		if n.ChildCount() > 0 {
			callee = strings.TrimSpace(bt.NodeText(n.Child(0)))
		}
		hasClosure := false
		for j := 0; j < n.ChildCount(); j++ {
			if bt.NodeType(n.Child(j)) == "argument_list" {
				al := n.Child(j)
				for k := 0; k < al.NamedChildCount(); k++ {
					if bt.NodeType(al.NamedChild(k)) == "func_literal" {
						hasClosure = true
					}
				}
			}
		}
		facts.CallExpressions = append(facts.CallExpressions, CallExpression{
			Callee:             callee,
			Line:               int(n.StartPoint().Row) + 1,
			HasClosure:         hasClosure,
			HasClosureArg:      hasClosure,
			HasClosureArgument: hasClosure,
			ClosureArg:         hasClosure,
			ClosureArgument:    hasClosure,
			ClosureAsArg:       hasClosure,
			ClosureAsArgument:  hasClosure,
		})
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectGoCalls(bt, n.Child(i), facts)
	}
}

func extractGoFunction(bt *gts.BoundTree, n *gts.Node) Function {
	fn := Function{
		StartLine: int(n.StartPoint().Row) + 1,
		EndLine:   int(n.EndPoint().Row) + 1,
	}
	isMethod := bt.NodeType(n) == "method_declaration"
	fn.Name = goFunctionName(bt, n, isMethod)
	paramLists := goFunctionParamLists(bt, n)
	if isMethod && len(paramLists) >= 1 {
		fn.Receiver = goFunctionReceiver(bt, paramLists[0])
	}
	paramsNode := goFunctionParamsNode(isMethod, paramLists)
	if paramsNode != nil {
		fn.Parameters = extractGoParameters(bt, paramsNode)
	}
	return fn
}

func goFunctionName(bt *gts.BoundTree, n *gts.Node, isMethod bool) string {
	if isMethod {
		for i := 0; i < n.ChildCount(); i++ {
			if bt.NodeType(n.Child(i)) == "field_identifier" {
				return bt.NodeText(n.Child(i))
			}
		}
		return ""
	}
	for i := 0; i < n.ChildCount(); i++ {
		if bt.NodeType(n.Child(i)) == "identifier" {
			return bt.NodeText(n.Child(i))
		}
	}
	return ""
}

func goFunctionParamLists(bt *gts.BoundTree, n *gts.Node) []*gts.Node {
	var out []*gts.Node
	for i := 0; i < n.ChildCount(); i++ {
		if bt.NodeType(n.Child(i)) == "parameter_list" {
			out = append(out, n.Child(i))
		}
	}
	return out
}

func goFunctionReceiver(bt *gts.BoundTree, recvNode *gts.Node) string {
	recv := strings.TrimSpace(bt.NodeText(recvNode))
	recv = strings.TrimPrefix(recv, "(")
	recv = strings.TrimSuffix(recv, ")")
	return strings.TrimSpace(recv)
}

func goFunctionParamsNode(isMethod bool, paramLists []*gts.Node) *gts.Node {
	if isMethod {
		if len(paramLists) >= 2 {
			return paramLists[1]
		}
		return nil
	}
	if len(paramLists) >= 1 {
		return paramLists[0]
	}
	return nil
}

func extractGoParameters(bt *gts.BoundTree, pl *gts.Node) []string {
	var out []string
	for i := 0; i < pl.ChildCount(); i++ {
		c := pl.Child(i)
		nt := bt.NodeType(c)
		if nt == "variadic_parameter_declaration" {
			out = append(out, extractGoVariadicParam(bt, c)...)
			continue
		}
		if nt != "parameter_declaration" {
			continue
		}
		out = append(out, extractGoParamDeclaration(bt, c)...)
	}
	return out
}

func extractGoVariadicParam(bt *gts.BoundTree, c *gts.Node) []string {
	var names []string
	var typeText string
	for j := 0; j < c.ChildCount(); j++ {
		child := c.Child(j)
		t := bt.NodeType(child)
		if t == "identifier" {
			names = append(names, bt.NodeText(child))
		} else if t != "..." && t != "," {
			typeText = bt.NodeText(child)
		}
	}
	if len(names) == 0 {
		if typeText != "" {
			return []string{"..." + typeText}
		}
		return nil
	}
	out := []string{}
	for _, name := range names {
		if typeText != "" {
			out = append(out, name+" ..."+typeText)
		} else {
			out = append(out, name)
		}
	}
	return out
}

func extractGoParamDeclaration(bt *gts.BoundTree, c *gts.Node) []string {
	var names []string
	var typeText string
	for j := 0; j < c.ChildCount(); j++ {
		child := c.Child(j)
		t := bt.NodeType(child)
		if t == "identifier" {
			names = append(names, bt.NodeText(child))
		} else if c.FieldNameForChild(j, bt.Language()) == "type" {
			typeText = bt.NodeText(child)
		} else if t != "," && typeText == "" {
			typeText = bt.NodeText(child)
		}
	}
	if typeText == "" && c.ChildCount() > 0 {
		typeText = bt.NodeText(c.Child(c.ChildCount() - 1))
	}
	if len(names) == 0 {
		if typeText != "" {
			return []string{typeText}
		}
		return nil
	}
	out := []string{}
	for _, name := range names {
		if typeText != "" {
			out = append(out, name+" "+typeText)
		} else {
			out = append(out, name)
		}
	}
	return out
}

func goStringLiteralValue(bt *gts.BoundTree, n *gts.Node) string {
	text := bt.NodeText(n)
	if len(text) >= 2 {
		first := text[0]
		last := text[len(text)-1]
		if (first == '"' && last == '"') || (first == '`' && last == '`') || (first == '\'' && last == '\'') {
			return text[1 : len(text)-1]
		}
	}
	return text
}

func attachGoCallsAndAssignments(bt *gts.BoundTree, root *gts.Node, fns []Function) {
	for i := range fns {
		target := findGoFunctionNode(bt, root, fns[i])
		if target == nil {
			continue
		}
		calls, callArgs, assigned := collectGoFunctionBody(bt, target)
		fns[i].Calls = calls
		if len(calls) == 1 && len(callArgs) == 1 {
			fns[i].Arguments = callArgs[0]
		}
		fns[i].Assigned = assigned
	}
}

func findGoFunctionNode(bt *gts.BoundTree, root *gts.Node, fn Function) *gts.Node {
	var target *gts.Node
	findGoFunctionNodeVisit(bt, root, fn, &target)
	return target
}

func findGoFunctionNodeVisit(bt *gts.BoundTree, n *gts.Node, fn Function, target **gts.Node) {
	if n == nil || *target != nil {
		return
	}
	if (bt.NodeType(n) == "function_declaration" || bt.NodeType(n) == "method_declaration") &&
		int(n.StartPoint().Row)+1 == fn.StartLine &&
		int(n.EndPoint().Row)+1 == fn.EndLine {
		*target = n
		return
	}
	for j := 0; j < n.ChildCount(); j++ {
		findGoFunctionNodeVisit(bt, n.Child(j), fn, target)
	}
}

func collectGoFunctionBody(bt *gts.BoundTree, target *gts.Node) ([]string, [][]string, []string) {
	calls := []string{}
	callArgs := [][]string{}
	assigned := []string{}
	collectGoFunctionBodyVisit(bt, target, target, &calls, &callArgs, &assigned)
	return calls, callArgs, assigned
}

func collectGoFunctionBodyVisit(bt *gts.BoundTree, n, target *gts.Node, calls *[]string, callArgs *[][]string, assigned *[]string) {
	if n == nil {
		return
	}
	t := bt.NodeType(n)
	if (t == "function_declaration" || t == "method_declaration" || t == "func_literal") && n != target {
		return
	}
	if t == "call_expression" && n.ChildCount() > 0 {
		*calls = append(*calls, strings.TrimSpace(bt.NodeText(n.Child(0))))
		*callArgs = append(*callArgs, goCallArgs(bt, n))
	}
	if t == "assignment_statement" || t == "short_var_declaration" || t == "inc_statement" || t == "dec_statement" {
		*assigned = append(*assigned, goAssignedNames(bt, n)...)
	}
	for j := 0; j < n.ChildCount(); j++ {
		collectGoFunctionBodyVisit(bt, n.Child(j), target, calls, callArgs, assigned)
	}
}

func goCallArgs(bt *gts.BoundTree, n *gts.Node) []string {
	args := []string{}
	for j := 0; j < n.ChildCount(); j++ {
		if bt.NodeType(n.Child(j)) == "argument_list" {
			al := n.Child(j)
			for k := 0; k < al.NamedChildCount(); k++ {
				c := al.NamedChild(k)
				txt := strings.TrimSpace(bt.NodeText(c))
				if txt != "" {
					args = append(args, txt)
				}
			}
			break
		}
	}
	return args
}

func goAssignedNames(bt *gts.BoundTree, n *gts.Node) []string {
	var assigned []string
	found := false
	for j := 0; j < n.ChildCount(); j++ {
		if bt.NodeType(n.Child(j)) == "expression_list" {
			el := n.Child(j)
			for k := 0; k < el.ChildCount(); k++ {
				ec := el.Child(k)
				if bt.NodeType(ec) == "," {
					continue
				}
				txt := strings.TrimSpace(bt.NodeText(ec))
				if txt != "" && txt != "_" {
					assigned = append(assigned, txt)
				}
			}
			found = true
			break
		}
	}
	if !found {
		assigned = append(assigned, goAssignedFallback(bt, n)...)
	}
	return assigned
}

func goAssignedFallback(bt *gts.BoundTree, n *gts.Node) []string {
	var assigned []string
	for j := 0; j < n.ChildCount(); j++ {
		c := n.Child(j)
		nt := bt.NodeType(c)
		if nt == "++" || nt == "--" {
			continue
		}
		txt := strings.TrimSpace(bt.NodeText(c))
		if txt != "" && txt != "_" && nt != "," {
			assigned = append(assigned, txt)
			break
		}
	}
	return assigned
}
