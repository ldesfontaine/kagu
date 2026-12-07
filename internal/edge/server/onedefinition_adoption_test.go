package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Un chemin relevé sur une machine n'entre dans une commande à coller en root
// (la prise en main) ni dans un droit que s'il passe un seul juge :
// shape.CleanDataPath, un chemin simple et propre (S-8, S-9, ARB-77 P8). Le
// motif seul (shape.DataPath) ne se lit que là : un second juge finirait par
// oublier path.Clean, et « /opt/../etc » passerait.
const cleanPathJudge = "internal/kit/shape/name.go"

// sftpFilesJudge : le fichier de clé et le known_hosts d'un dépôt SFTP entrent
// dans les arguments de ssh que restic découpe comme un shell (T09-13) : on n'y
// vérifie que l'absence d'espace et de guillemet, sans rien copier ni donner à
// un droit. Seule exception au juge unique.
const sftpFilesJudge = "internal/domain/restic/command.go"

// rawDataPathCalls relève les appels à shape.DataPath d'un fichier, et ceux à
// DataPath dans le paquet shape lui-même.
func rawDataPathCalls(fileSet *token.FileSet, file *ast.File) []string {
	inShape := file.Name.Name == "shape"
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fun := call.Fun.(type) {
		case *ast.SelectorExpr:
			if fun.Sel.Name == "DataPath" && isIdent(fun.X, "shape") {
				found = append(found, fileSet.Position(call.Pos()).String())
			}
		case *ast.Ident:
			if inShape && fun.Name == "DataPath" {
				found = append(found, fileSet.Position(call.Pos()).String())
			}
		}
		return true
	})
	return found
}

func TestOneDefinition_AdoptionPathsAreJudgedOnce(t *testing.T) {
	checked := 0
	var homes []string
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		for _, position := range rawDataPathCalls(fileSet, file) {
			if relativeToModule(path) == sftpFilesJudge {
				continue
			}
			if relativeToModule(path) != cleanPathJudge {
				t.Errorf("%s : un chemin se juge par shape.CleanDataPath (%s), jamais par le motif seul", position, cleanPathJudge)
				continue
			}
			homes = append(homes, position)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	if len(homes) != 1 {
		t.Errorf("le motif se lit %d fois dans %s, une seule attendue (CleanDataPath) : %v", len(homes), cleanPathJudge, homes)
	}
}

func TestOneDefinition_AdoptionPathGuardCatchesItsFault(t *testing.T) {
	source := `package directory

import "github.com/ldesfontaine/kagu/internal/kit/shape"

func copyCommand(source string) bool { return shape.DataPath(source) }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "adopt.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if found := rawDataPathCalls(fileSet, file); len(found) != 1 {
		t.Fatalf("found %v, want the second judge", found)
	}
}
