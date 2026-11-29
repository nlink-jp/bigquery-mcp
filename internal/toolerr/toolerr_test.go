package toolerr_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/bigquery-mcp/internal/toolerr"
)

// fromMCPTool are the codes this package takes from mcptool by name.
var fromMCPTool = map[string]string{
	"CodeInvalidArguments": mcptool.CodeInvalidArguments,
	"CodeMissingArgument":  mcptool.CodeMissingArgument,
	"CodeInternal":         mcptool.CodeInternal,
}

// declaredCodes reads the value of every Code* constant toolerr.go declares,
// so a code added later is held to the list too.
func declaredCodes(t *testing.T) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "toolerr.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, d := range file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, n := range vs.Names {
				if len(n.Name) <= 4 || n.Name[:4] != "Code" {
					continue
				}
				if i >= len(vs.Values) {
					t.Fatalf("%s has no value of its own; this test reads each code's value", n.Name)
				}
				var value string
				switch v := vs.Values[i].(type) {
				case *ast.BasicLit:
					s, err := strconv.Unquote(v.Value)
					if err != nil {
						t.Fatalf("%s: %v", n.Name, err)
					}
					value = s
				case *ast.SelectorExpr:
					s, ok := fromMCPTool[v.Sel.Name]
					if x, isIdent := v.X.(*ast.Ident); !ok || !isIdent || x.Name != "mcptool" {
						t.Fatalf("%s takes its value from %v, which this test cannot read", n.Name, v)
					}
					value = s
				default:
					t.Fatalf("%s: a value this test cannot read", n.Name)
				}
				if out[value] {
					t.Errorf("%s repeats the code %q", n.Name, value)
				}
				out[value] = true
			}
		}
	}
	return out
}

// Every code this package declares has exactly one row in Codes, and Codes
// documents nothing else — get_usage prints that list, and an agent
// branches on these strings.
func TestEveryCodeIsDocumentedOnce(t *testing.T) {
	declared := declaredCodes(t)
	if len(declared) < 16 {
		t.Fatalf("read %d codes from the source; the test is watching too little", len(declared))
	}
	rows := map[string]int{}
	for _, c := range toolerr.Codes {
		rows[c.Code]++
		if c.Code == "" || c.Cause == "" || c.Recovery == "" || c.Retryable == "" {
			t.Errorf("a row has an empty column: %+v", c)
		}
		if !declared[c.Code] {
			t.Errorf("Codes documents %q, which no constant declares", c.Code)
		}
	}
	for code := range declared {
		if rows[code] != 1 {
			t.Errorf("%s has %d rows in Codes, want 1", code, rows[code])
		}
	}
}
