package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// La forme d'un hôte a une seule définition, shape.CanonicalHost (R-D5-16 ;
// AGENTS.md, « une logique, une définition »). La garde lit le source : hors
// de internal/kit/shape, aucun appel qui met un hôte en minuscules (ToLower
// d'un Hostname()), qui retire son point final (TrimSuffix(…, ".")) ou qui le
// passe en ASCII (idna, que le module n'importe pas).

const shapeDir = "internal/kit/shape/"

// handWrittenHostForms relève les gestes de forme d'hôte écrits à la main :
// « position: geste ».
func handWrittenHostForms(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		at := fileSet.Position(call.Pos()).String()
		if call, ok := isSelectorCall(node, "strings", "ToLower"); ok && len(call.Args) == 1 && mentionsHostname(call.Args[0]) {
			found = append(found, at+": strings.ToLower du Hostname()")
		}
		for _, trimmer := range []string{"TrimSuffix", "TrimRight"} {
			if call, ok := isSelectorCall(node, "strings", trimmer); ok && len(call.Args) == 2 && isStringLiteral(call.Args[1], ".") {
				found = append(found, at+": strings."+trimmer+"(…, \".\")")
			}
		}
		return true
	})
	for _, imported := range file.Imports {
		if path, err := strconv.Unquote(imported.Path.Value); err == nil && path == "golang.org/x/net/idna" {
			found = append(found, fileSet.Position(imported.Pos()).String()+": import de idna")
		}
	}
	return found
}

func mentionsHostname(expression ast.Expr) bool {
	mentioned := false
	ast.Inspect(expression, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == "Hostname" {
			mentioned = true
		}
		return !mentioned
	})
	return mentioned
}

func isStringLiteral(expression ast.Expr, want string) bool {
	literal, ok := expression.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return false
	}
	text, err := strconv.Unquote(literal.Value)
	return err == nil && text == want
}

func TestOneDefinition_HostForm(t *testing.T) {
	requireNoneOutside(t, shapeDir, handWrittenHostForms,
		"la forme d'un hôte est shape.CanonicalHost ; une autre écriture se déclare dans oneDefinitionExceptions")
}

func TestOneDefinition_HostFormGuardCatchesItsFault(t *testing.T) {
	const faulty = `package faulty

import (
	"net/url"
	"strings"

	"golang.org/x/net/idna"
)

func lowered(u *url.URL) string { return strings.ToLower(u.Hostname()) }

func dotless(host string) string { return strings.TrimSuffix(host, ".") }

func ascii(host string) string { out, _ := idna.Lookup.ToASCII(host); return out }

func fine(host string) string { return strings.TrimSuffix(host, "/") }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if found := handWrittenHostForms(fileSet, file); len(found) != 3 {
		t.Fatalf("la garde doit voir trois gestes (ToLower, TrimSuffix, idna), elle en voit %d : %v", len(found), found)
	}
}
