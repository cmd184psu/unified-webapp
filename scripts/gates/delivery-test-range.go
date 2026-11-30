// delivery-test-range reports source ranges for named, top-level Go test
// declarations in changed test files. The gate separately verifies execution.
package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os"
)

type sourceRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

func main() {
	name := os.Args[1]
	var files []string
	if err := json.NewDecoder(os.Stdin).Decode(&files); err != nil {
		log.Fatal(err)
	}

	ranges := make(map[string]sourceRange)
	for _, file := range files {
		positions := token.NewFileSet()
		syntax, err := parser.ParseFile(positions, file, nil, parser.SkipObjectResolution)
		if err != nil {
			log.Fatal(err)
		}
		for _, declaration := range syntax.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if ok && function.Recv == nil && function.Body != nil && function.Name.Name == name {
				ranges[file] = sourceRange{
					Start: positions.Position(function.Pos()).Line,
					End:   positions.Position(function.End()).Line,
				}
			}
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(ranges); err != nil {
		log.Fatal(err)
	}
}
