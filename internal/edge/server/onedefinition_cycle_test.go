package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// T06-36 (ARB-48) : le cycle de depends_on se juge dans agentwire, une fois,
// pour l'annuaire, le rendu du serveur et l'agent. Cette garde refuse, hors
// de agentwire, une fonction qui lit les dépendances d'une unité et nomme
// un parcours de graphe (cycle, visiting, topologie…) : c'est un second juge.
// Une exception se déclare ici, avec sa raison.

const agentwireDir = "internal/wire/agentwire/"

var dependsOnCycleExceptions = map[string]string{}

var graphWalkWord = regexp.MustCompile(`(?i)cycle|visiting|onstack|inprogress|topolog|indegree`)

// secondCycleJudges relève, dans file, les fonctions qui lisent un champ ou
// une variable nommés depends_on et qui nomment un parcours de graphe.
func secondCycleJudges(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		readsDependsOn, walksGraph := false, false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.SelectorExpr:
				readsDependsOn = readsDependsOn || strings.EqualFold(typed.Sel.Name, "DependsOn")
				walksGraph = walksGraph || graphWalkWord.MatchString(typed.Sel.Name)
			case *ast.Ident:
				readsDependsOn = readsDependsOn || strings.EqualFold(typed.Name, "dependsOn")
				walksGraph = walksGraph || graphWalkWord.MatchString(typed.Name)
			}
			return true
		})
		if readsDependsOn && walksGraph {
			found = append(found, fileSet.Position(function.Pos()).String()+" "+function.Name.Name)
		}
	}
	return found
}

func TestOneDefinition_TheDependsOnCycleHasOneJudge(t *testing.T) {
	// Témoin positif : la garde voit un second juge écrit à la main.
	const handWritten = `package x
func hasLoop(units []Unit) bool {
	visiting := map[string]bool{}
	var walk func(name string) bool
	walk = func(name string) bool {
		for _, next := range byName[name].DependsOn {
			if visiting[next] || walk(next) { return true }
		}
		return false
	}
	return walk(units[0].Name)
}`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "x.go", handWritten, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := secondCycleJudges(fileSet, file); len(got) != 1 {
		t.Fatalf("the guard misses a hand-written cycle check: %v", got)
	}

	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		relative := filepath.ToSlash(strings.TrimPrefix(path, moduleRoot()+string(filepath.Separator)))
		if strings.HasPrefix(relative, agentwireDir) {
			return
		}
		if _, excepted := dependsOnCycleExceptions[relative]; excepted {
			return
		}
		for _, found := range secondCycleJudges(fileSet, file) {
			t.Errorf("%s: a second judge of the depends_on cycle, call agentwire's: %s", relative, found)
		}
	})
}
