package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// T06-26 (PREP-T06-26.md) : « un tireur de plus par secret » est le piège du
// ticket. Un secret en base64url se tire à un seul endroit, dans
// internal/kit (le tireur à trois formes) ; drawPassword
// (internal/domain/restic/links.go) l'appelle au lieu de tirer lui-même.

// secretDrawerHome : la famille où vit le tireur ; son paquet est un point
// ouvert (PREP-T06-26.md, P2).
const secretDrawerHome = "internal/kit/"

// base64URLDraws relève les fonctions qui écrivent en base64url l'aléa qu'elles
// viennent de tirer (rand.Read(x) puis base64.RawURLEncoding.EncodeToString(x)) :
// un secret base64url tiré à la main. Chiffrer puis écrire le chiffré (le nonce
// seul est tiré) n'en est pas un.
func base64URLDraws(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		drawn, encoded := map[string]bool{}, map[string]bool{}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			if call, ok := isSelectorCall(node, "rand", "Read"); ok && len(call.Args) == 1 {
				if buffer, ok := call.Args[0].(*ast.Ident); ok {
					drawn[buffer.Name] = true
				}
			}
			if call, ok := node.(*ast.CallExpr); ok && isRawURLEncode(call) && len(call.Args) == 1 {
				if buffer, ok := call.Args[0].(*ast.Ident); ok {
					encoded[buffer.Name] = true
				}
			}
			return true
		})
		for name := range drawn {
			if encoded[name] {
				found = append(found, fileSet.Position(function.Pos()).String()+": "+function.Name.Name)
				break
			}
		}
	}
	return found
}

// isRawURLEncode : l'appel base64.RawURLEncoding.EncodeToString(…).
func isRawURLEncode(call *ast.CallExpr) bool {
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "EncodeToString" {
		return false
	}
	encoding, ok := method.X.(*ast.SelectorExpr)
	return ok && encoding.Sel.Name == "RawURLEncoding" && isIdent(encoding.X, "base64")
}

func TestOneDefinition_ABase64URLSecretIsDrawnOnceInKit(t *testing.T) {
	var inKit, elsewhere []string
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		draws := base64URLDraws(fileSet, file)
		if isUnder(path, secretDrawerHome) {
			inKit = append(inKit, draws...)
			return
		}
		elsewhere = append(elsewhere, draws...)
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	for _, at := range elsewhere {
		t.Errorf("%s : un secret base64url se tire par le tireur de %s", at, secretDrawerHome)
	}
	if len(inKit) != 1 {
		t.Errorf("le tireur base64url s'écrit %d fois dans %s, une seule attendue : %s", len(inKit), secretDrawerHome, strings.Join(inKit, " ; "))
	}
}

func TestOneDefinition_TheBase64URLDrawGuardCatchesItsFault(t *testing.T) {
	const faulty = `package faulty

import (
	"crypto/rand"
	"encoding/base64"
)

func drawToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func encodeOnly(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

func sealWithNonce(plain []byte) string {
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(append(nonce, plain...))
}
`
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "faulty.go", faulty, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64URLDraws(fileSet, file); len(got) != 1 || !strings.HasSuffix(got[0], ": drawToken") {
		t.Fatalf("hand-drawn base64url secret: %v", got)
	}
}
