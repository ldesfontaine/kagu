package server

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// T06-33 (PREP-T06-33.md) : {{kagu:NOM}} se lit à un seul endroit, que
// l'annuaire, le serveur et l'agent appellent ; et rien, côté agent ni dans
// le protocole, n'interprète un gabarit ou une variable d'environnement dans
// un fichier.

// Ce qui porte « {{ » sans lire une référence de fichier déclaré.
var fileRefBraceExceptions = map[string]string{
	"internal/edge/server/spa.go": "le nom du produit posé dans index.html",
	// Juge la forme du secret d'une route fixe du proxy (secret_value), pas le
	// contenu d'un fichier : un produit en minuscules, un nom en majuscules.
	// Une famille plus basse que wire ; les fondre est à décider (T06-33).
	"internal/fact/proxyroute/fixed.go": "la forme du secret d'une route fixe",
}

// stringLiterals relève, pour chaque fichier de production, les littéraux
// qui vérifient keep.
func stringLiterals(t *testing.T, keep func(path, value string) bool) []string {
	t.Helper()
	var found []string
	root := moduleRoot()
	forEachGoFile(t, root, false, func(path string, fileSet *token.FileSet, file *ast.File) {
		relative, _ := filepath.Rel(root, path)
		relative = filepath.ToSlash(relative)
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(literal.Value)
			if err == nil && keep(relative, value) && !slices.Contains(found, relative) {
				found = append(found, relative)
			}
			return true
		})
	})
	return found
}

// TestOneDefinition_AFileReferenceIsReadInOnePlace : la forme d'une
// référence ({{, le nom du produit, :) s'écrit dans un seul fichier, sous
// internal/kit ou internal/wire, que les deux côtés lisent.
func TestOneDefinition_AFileReferenceIsReadInOnePlace(t *testing.T) {
	found := stringLiterals(t, func(path, value string) bool {
		_, excepted := fileRefBraceExceptions[path]
		return strings.Contains(value, "{{") && !excepted
	})
	if len(found) != 1 {
		t.Fatalf("the reference shape is written in %v, want one file", found)
	}
	if !strings.HasPrefix(found[0], "internal/kit/") && !strings.HasPrefix(found[0], "internal/wire/") {
		t.Fatalf("the reference shape lives in %s, out of reach of one side", found[0])
	}
}

// Le piège du ticket : $host, ${VAR}, {{ .Values }} restent tels quels. Ni
// l'agent ni le protocole n'emploient un moteur de gabarit ou l'expansion
// des variables d'environnement.
func TestFileRefs_NothingExpandsATemplateOrAVariable(t *testing.T) {
	root := moduleRoot()
	forbiddenImports := []string{"text/template", "html/template"}
	forbiddenCalls := []string{"Expand", "ExpandEnv"}
	for _, dir := range []string{"internal/edge/agent", "internal/wire/agentwire"} {
		forEachGoFile(t, filepath.Join(root, dir), false, func(path string, fileSet *token.FileSet, file *ast.File) {
			for _, spec := range file.Imports {
				imported, _ := strconv.Unquote(spec.Path.Value)
				if slices.Contains(forbiddenImports, imported) {
					t.Errorf("%s imports %s", path, imported)
				}
			}
			ast.Inspect(file, func(node ast.Node) bool {
				selector, ok := node.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "os" && slices.Contains(forbiddenCalls, selector.Sel.Name) {
					t.Errorf("%s calls os.%s", fileSet.Position(selector.Pos()), selector.Sel.Name)
				}
				return true
			})
		})
	}
}

// Le piège du ticket : la raison d'agent variable_missing et le genre
// variable_missing de la liste « à traiter » (T06-24) sont deux listes
// fermées, même mot. Chacune le déclare une fois, à sa place : la raison
// dans agentwire, le genre par attention.Define. Aucun autre fichier de
// production n'écrit le mot.
func TestVariableMissing_EachListDeclaresItsOwnWord(t *testing.T) {
	found := stringLiterals(t, func(_, value string) bool { return value == "variable_missing" })
	slices.Sort(found)
	want := []string{"internal/view/attention/attention.go", "internal/wire/agentwire/order.go"}
	if !slices.Equal(found, want) {
		t.Fatalf("variable_missing is written in %v, want %v", found, want)
	}
}
