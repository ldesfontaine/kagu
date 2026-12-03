package server

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// Le motif d'un nom de variable, ^[A-Za-z_][A-Za-z0-9_]{0,63}$ (D1 §5,
// D3 §5) : les clés d'env d'une unité, les noms de service_variables et
// les noms du rapport de déploiement le partagent (T06-08, T06-17, T06-24).
// Il s'écrit une fois ; les autres l'appellent. Seul un nom de variable
// commence par une lettre ou un souligné, majuscule ou minuscule : un
// littéral qui s'ouvre ainsi en est une copie.
const variableNamePatternStart = "^[A-Za-z_]"

// variableNamePatterns relève les littéraux qui ouvrent un motif de nom de
// variable.
func variableNamePatterns(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(literal.Value)
		if err == nil && strings.HasPrefix(value, variableNamePatternStart) {
			found = append(found, fileSet.Position(literal.Pos()).String())
		}
		return true
	})
	return found
}

// TestOneDefinition_TheVariableNameShapeIsWrittenOnce : une seule
// définition du motif dans le code (tests exclus), et elle existe.
func TestOneDefinition_TheVariableNameShapeIsWrittenOnce(t *testing.T) {
	var found []string
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if isException(path) {
			return
		}
		found = append(found, variableNamePatterns(fileSet, file)...)
	})
	if len(found) != 1 {
		t.Fatalf("the variable name shape is written %d times, want once (agentwire.IsComposeEnvKey): %v", len(found), found)
	}
}
