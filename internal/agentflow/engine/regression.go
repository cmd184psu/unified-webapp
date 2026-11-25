package engine

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func regressionSource(worktree string, proof model.RegressionProof) ([]byte, error) {
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Lstat(proof.File)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular test file", proof.File)
	}
	src, err := root.Open(proof.File)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	const maxTestBytes = 2 << 20
	data, err := io.ReadAll(io.LimitReader(src, maxTestBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTestBytes {
		return nil, fmt.Errorf("%s exceeds the regression source size limit", proof.File)
	}
	file, err := parser.ParseFile(token.NewFileSet(), proof.File, data, 0)
	if err != nil {
		return nil, err
	}
	for _, decl := range file.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok && f.Recv == nil && f.Name.Name == proof.Test {
			return data, nil
		}
	}
	return nil, fmt.Errorf("%s does not declare %s", proof.File, proof.Test)
}
