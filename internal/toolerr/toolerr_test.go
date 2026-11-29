package toolerr_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"

	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// Every Code* constant this package declares has exactly one row in Codes —
// get_usage prints that list, and an agent branches on these strings. The
// names are read from the source, so a code added later is held to it too.
func TestEveryCodeIsDocumentedOnce(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "toolerr.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared := 0
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
			for _, spec := range g.Specs {
				for _, n := range spec.(*ast.ValueSpec).Names {
					if len(n.Name) > 4 && n.Name[:4] == "Code" {
						declared++
					}
				}
			}
		}
	}
	rows := map[string]int{}
	for _, c := range toolerr.Codes {
		rows[c.Code]++
		if c.Code == "" || c.Cause == "" || c.Recovery == "" || c.Retryable == "" {
			t.Errorf("a row has an empty column: %+v", c)
		}
	}
	for code, n := range rows {
		if n != 1 {
			t.Errorf("%s is listed %d times", code, n)
		}
	}
	if declared < 16 || len(rows) != declared {
		t.Errorf("the source declares %d codes, Codes documents %d", declared, len(rows))
	}
}
