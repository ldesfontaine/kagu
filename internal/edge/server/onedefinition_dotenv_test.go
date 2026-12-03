package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"testing"
)

// La lecture d'un .env comme Compose le lit (bibliothèque dotenv de Compose)
// n'a qu'une maison : la fonction de l'agent que le masquage (envSecrets) et
// le rapport des noms (T06-17, C-13) appellent tous deux. Un second découpeur
// finirait par ne pas couper pareil : un nom rapporté que le masque ne
// connaît pas, ou l'inverse.
const (
	dotenvPackage = "github.com/compose-spec/compose-go/v2/dotenv"
	dotenvHome    = "internal/edge/agent/docker.go"
)

// dotenvCalls relève les appels à la bibliothèque dotenv dans un fichier,
// sous le nom qu'il lui donne à l'import.
func dotenvCalls(fileSet *token.FileSet, file *ast.File) []string {
	local := ""
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil || imported != dotenvPackage {
			continue
		}
		local = path.Base(imported)
		if spec.Name != nil {
			local = spec.Name.Name
		}
	}
	if local == "" {
		return nil
	}
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if ok && isIdent(selector.X, local) {
			found = append(found, fileSet.Position(call.Pos()).String())
		}
		return true
	})
	return found
}

func TestOneDefinition_TheEnvFileIsReadOnce(t *testing.T) {
	var calls []string
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		for _, position := range dotenvCalls(fileSet, file) {
			calls = append(calls, position)
			if relative := relativeToModule(path); relative != dotenvHome {
				t.Errorf("%s : un .env ne se lit que dans %s, par la fonction qu'envSecrets appelle", position, dotenvHome)
			}
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	if len(calls) != 1 {
		t.Errorf("le .env se lit en %d endroits, un seul attendu : %v", len(calls), calls)
	}
}

func TestOneDefinition_TheEnvGuardCatchesItsFault(t *testing.T) {
	source := `package agent

import envfile "github.com/compose-spec/compose-go/v2/dotenv"

func names(env string) { _, _ = envfile.UnmarshalBytesWithLookup([]byte(env), nil) }

func values(env string) { _, _ = envfile.Read(env) }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "agent.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if found := dotenvCalls(fileSet, file); len(found) != 2 {
		t.Fatalf("found %v, want the two readers under their alias", found)
	}
}
