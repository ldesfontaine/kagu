package agent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Une section du protocole sans cas dans restore ne reviendrait jamais au
// tampon après un 400 d'un ancien serveur : le lot serait perdu sans bruit.
func TestR_ARB314_RestoreHasACaseForEverySignalSection(t *testing.T) {
	values := sectionConstantValues(t, "../../wire/agentwire/wire.go")
	var cased []string
	for _, name := range restoreCaseNames(t, "run.go") {
		value, ok := values[name]
		if !ok {
			t.Errorf("restore: case agentwire.%s is not a Section constant of the wire", name)
			continue
		}
		cased = append(cased, value)
	}

	for _, section := range agentwire.SignalSections() {
		if !slices.Contains(cased, section) {
			t.Errorf("restore has no case for the signal section %q", section)
		}
	}
	for _, section := range cased {
		if !slices.Contains(agentwire.SignalSections(), section) {
			t.Errorf("restore has a case for %q, which SignalSections() does not list", section)
		}
	}
}

// sectionConstantValues lit les constantes Section* du fil : nom -> valeur.
func sectionConstantValues(t *testing.T, path string) map[string]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, declaration := range file.Decls {
		general, isGeneral := declaration.(*ast.GenDecl)
		if !isGeneral || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			value := spec.(*ast.ValueSpec)
			for i, name := range value.Names {
				literal, isLiteral := value.Values[i].(*ast.BasicLit)
				if !strings.HasPrefix(name.Name, "Section") || !isLiteral {
					continue
				}
				unquoted, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				values[name.Name] = unquoted
			}
		}
	}
	return values
}

// restoreCaseNames rend les noms agentwire.X des cas du switch de restore.
func restoreCaseNames(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, declaration := range file.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if !isFunction || function.Name.Name != "restore" || function.Recv == nil {
			continue
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			clause, isClause := node.(*ast.CaseClause)
			if !isClause {
				return true
			}
			for _, expression := range clause.List {
				if selector, isSelector := expression.(*ast.SelectorExpr); isSelector {
					names = append(names, selector.Sel.Name)
				}
			}
			return true
		})
	}
	if len(names) == 0 {
		t.Fatal("restore has no case: the guard no longer reads it")
	}
	return names
}
