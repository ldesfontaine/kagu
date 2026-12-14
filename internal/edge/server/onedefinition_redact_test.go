package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// Le masquage des valeurs d'un .env (R-D3-9, R-SEC-6) a une seule définition :
// internal/kit/redact remplace (Text), et envSecrets, côté agent, lit le .env
// pour en tirer les secrets (Secrets). Un second masque finirait par oublier
// une forme (URL, base64, citée) : le secret sortirait dans un journal.
const (
	redactHome       = "internal/kit/redact/"
	testSupportHome  = "internal/kit/testkit/"
	envSecretsHome   = "internal/edge/agent/docker.go"
	envSecretsName   = "envSecrets"
	envMarkerLiteral = "[.env]"
)

// envRedactionExceptions : les endroits qui masquent ou tirent des secrets
// sans passer par la définition, avec la raison. Chemin → raison.
var envRedactionExceptions = map[string]string{}

// replacesByHand dit si l'appel est un remplacement de la bibliothèque
// standard : strings.ReplaceAll, strings.Replace ou strings.NewReplacer.
func replacesByHand(node ast.Node) (*ast.CallExpr, bool) {
	for _, name := range []string{"ReplaceAll", "Replace", "NewReplacer"} {
		if call, ok := isSelectorCall(node, "strings", name); ok {
			return call, true
		}
	}
	return nil, false
}

// isEnvMarker dit si l'expression est redact.EnvMarker ou le littéral « [.env] ».
func isEnvMarker(expr ast.Expr) bool {
	if selector, ok := expr.(*ast.SelectorExpr); ok {
		return selector.Sel.Name == "EnvMarker" && isIdent(selector.X, "redact")
	}
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return false
	}
	text, err := strconv.Unquote(literal.Value)
	return err == nil && text == envMarkerLiteral
}

// markerReplacements relève chaque remplacement à la main qui pose le
// marqueur du .env : « position ».
func markerReplacements(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := replacesByHand(node)
		if !ok {
			return true
		}
		for _, argument := range call.Args {
			if isEnvMarker(argument) {
				found = append(found, fileSet.Position(call.Pos()).String())
				break
			}
		}
		return true
	})
	return found
}

// secretDerivations relève chaque fonction qui appelle redact.Secrets :
// « position: fonction ». Une fonction anonyme compte pour celle qui la porte.
func secretDerivations(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if call, ok := isSelectorCall(node, "redact", "Secrets"); ok {
				found = append(found, fileSet.Position(call.Pos()).String()+": "+function.Name.Name)
			}
			return true
		})
	}
	return found
}

func TestOneDefinition_EnvRedaction(t *testing.T) {
	checked := 0
	derivations := 0
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		if isUnder(path, redactHome) {
			return
		}
		checked++
		if _, excepted := envRedactionExceptions[relativeToModule(path)]; excepted {
			return
		}
		for _, position := range markerReplacements(fileSet, file) {
			t.Errorf("%s : le marqueur du .env se pose par redact.Text, jamais par un remplacement à la main", position)
		}
		// Le code d'essai ne tire pas les secrets d'un .env : testkit.WitnessForms
		// cherche les formes que le masque rend (FIX-T0628-BASE64).
		if strings.HasSuffix(path, "_test.go") || isUnder(path, testSupportHome) {
			return
		}
		for _, found := range secretDerivations(fileSet, file) {
			derivations++
			position, function, _ := strings.Cut(found, ": ")
			if relativeToModule(path) != envSecretsHome || function != envSecretsName {
				t.Errorf("%s : les secrets d'un .env se tirent dans %s (%s), pas dans %s", position, envSecretsName, envSecretsHome, function)
			}
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	if derivations != 1 {
		t.Errorf("redact.Secrets s'appelle en %d endroits, un seul attendu (%s dans %s)", derivations, envSecretsName, envSecretsHome)
	}
}

func TestOneDefinition_EnvRedactionGuardCatchesItsFault(t *testing.T) {
	const faulty = `package faulty

import (
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/redact"
)

func byMarker(line, secret string) string { return strings.ReplaceAll(line, secret, redact.EnvMarker) }

func byLiteral(line, secret string) string { return strings.ReplaceAll(line, secret, "[.env]") }

func byReplacer(secret string) *strings.Replacer { return strings.NewReplacer(secret, "[.env]") }

func secondReader(values []string) []string { return redact.Secrets(values) }

func fine(line string) string { return strings.ReplaceAll(line, "a", "b") }
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if found := markerReplacements(fileSet, file); len(found) != 3 {
		t.Errorf("found %v, want the three hand-written masks", found)
	}
	if found := secretDerivations(fileSet, file); len(found) != 1 || !strings.HasSuffix(found[0], ": secondReader") {
		t.Errorf("found %v, want the second reader", found)
	}
}
