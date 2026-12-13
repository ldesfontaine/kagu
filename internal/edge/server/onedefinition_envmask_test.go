package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// Masquer les valeurs d'un .env (R-D3-9) n'a qu'une définition : envSecrets,
// que la sortie de Compose et la capture d'un échec (R-G1-3) appellent. Une
// fonction de l'agent qui lit un .env (envOf) et remplace du texte
// (redact.Text, redactLines) sans passer par envSecrets écrit un second masque,
// qui finirait par ne pas couvrir les mêmes formes.
const (
	envMaskHome  = "internal/edge/agent/"
	envMaskRead  = "envOf"
	envMaskDraw  = "envSecrets"
	envMaskApply = "redact.Text redactLines"
)

// envMaskers relève, dans un fichier, les fonctions qui lisent un .env et
// remplacent du texte sans appeler envSecrets.
func envMaskers(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		called := map[string]bool{}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				switch callee := call.Fun.(type) {
				case *ast.Ident:
					called[callee.Name] = true
				case *ast.SelectorExpr:
					// Appel qualifié : redact.Text.
					if owner, ok := callee.X.(*ast.Ident); ok {
						called[owner.Name+"."+callee.Sel.Name] = true
					}
				}
			}
			return true
		})
		replaces := false
		for _, name := range strings.Fields(envMaskApply) {
			replaces = replaces || called[name]
		}
		if called[envMaskRead] && replaces && !called[envMaskDraw] {
			found = append(found, fileSet.Position(function.Pos()).String())
		}
	}
	return found
}

func TestOneDefinition_TheEnvMaskIsEnvSecrets(t *testing.T) {
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if !strings.HasPrefix(relativeToModule(path), envMaskHome) {
			return
		}
		checked++
		for _, position := range envMaskers(fileSet, file) {
			t.Errorf("%s : une fonction lit un .env et masque sans passer par %s (R-D3-9)", position, envMaskDraw)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
}

func TestOneDefinition_TheEnvMaskGuardCatchesItsFault(t *testing.T) {
	source := `package agent

func ownMask(dir string) string { return redact.Text("x", []string{envOf(dir)}, redact.EnvMarker) }

func fine(dir string) string { return redact.Text("x", envSecrets(envOf(dir), nil), redact.EnvMarker) }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "agent.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if found := envMaskers(fileSet, file); len(found) != 1 {
		t.Fatalf("found %v, want only ownMask", found)
	}
}
