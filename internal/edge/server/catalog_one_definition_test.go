package server

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Les gardes « une logique, une définition » de « Ce que ça ajoute ». Elles
// lisent le source, comme onedefinition_test.go.

const twoGibibytes = int64(2) << 30

// integerValue évalue une expression faite de nombres, de << et de * : assez
// pour reconnaître `2 << 30`, `2 * 1024 * 1024 * 1024` et `2147483648`.
func integerValue(expr ast.Expr) (int64, bool) {
	switch node := expr.(type) {
	case *ast.BasicLit:
		if node.Kind != token.INT {
			return 0, false
		}
		value, err := strconv.ParseInt(strings.ReplaceAll(node.Value, "_", ""), 0, 64)
		return value, err == nil
	case *ast.ParenExpr:
		return integerValue(node.X)
	case *ast.BinaryExpr:
		left, okLeft := integerValue(node.X)
		right, okRight := integerValue(node.Y)
		if !okLeft || !okRight {
			return 0, false
		}
		switch node.Op {
		case token.SHL:
			if right < 0 || right > 40 {
				return 0, false
			}
			return left << right, true
		case token.MUL:
			return left * right, true
		}
	}
	return 0, false
}

// twoGibibyteDefinitions relève, dans le source de production, chaque nom de
// constante ou de variable dont la valeur est 2 Gio et qui parle de place
// libre : `MinFreeDiskBytes`. (`maxAnnouncedSize = 2 << 30` de
// l'agent est une autre borne : celle d'un colis.)
func twoGibibyteDefinitions(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	spaceWord := regexp.MustCompile(`(?i)free|floor|disk|space`)
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for index, name := range spec.Names {
				if index >= len(spec.Values) {
					continue
				}
				if value, ok := integerValue(spec.Values[index]); ok && value == twoGibibytes && spaceWord.MatchString(name.Name) {
					found[name.Name+" "+fileSet.Position(spec.Pos()).String()] = filepath.ToSlash(path)
				}
			}
			return true
		})
	})
	return found
}

// R-D6-9 : le plancher de 2 Gio libres est écrit une fois, dans
// internal/wire/agentwire, lu par l'agent (qui refuse) et par le serveur (qui
// bloque avant). L'agent n'en a pas de copie.
func TestR_D6_9_TheTwoGibFloorIsDefinedOnceInAgentwire(t *testing.T) {
	definitions := twoGibibyteDefinitions(t)
	var places []string
	for _, place := range definitions {
		places = append(places, place)
	}
	slices.Sort(places)
	if len(places) != 1 || !strings.Contains(places[0], "internal/wire/agentwire/") {
		t.Fatalf("le plancher de 2 Gio libres est défini à %d endroit(s) : %v ; want un seul, sous internal/wire/agentwire/ (l'agent et le serveur le lisent)", len(places), places)
	}
}

// Le code du catalogue n'écrit aucun 2 Gio à lui : ni dans `internal/view/manifest`,
// ni dans `internal/domain/catalog`, ni dans les routes du catalogue.
func TestR_D6_9_NoCatalogCodeWritesItsOwnTwoGibFloor(t *testing.T) {
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		slashed := filepath.ToSlash(path)
		isCatalogCode := strings.Contains(slashed, "internal/view/manifest/") ||
			strings.Contains(slashed, "internal/domain/catalog/") ||
			strings.Contains(slashed, "internal/edge/server/api_catalog")
		if !isCatalogCode {
			return
		}
		ast.Inspect(file, func(node ast.Node) bool {
			expr, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			if value, ok := integerValue(expr); ok && value == twoGibibytes {
				t.Errorf("%s : un 2 Gio écrit à la main ; le plancher se lit d'agentwire", fileSet.Position(expr.Pos()))
			}
			return true
		})
	})
}

// « Ce que ça ajoute » se demande au plan d'`apply` : la fonction qui le
// calcule vit dans internal/view/manifest (Q-T08-01-1 (a)) et appelle Plan ;
// aucune autre en porte le nom.
func TestR_D6_9_WhatItAddsIsAskedOfTheApplyPlanAndLivesInManifestOnly(t *testing.T) {
	var homes, callsPlan []string
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || !strings.EqualFold(function.Name.Name, "WhatItAdds") {
				continue
			}
			homes = append(homes, filepath.ToSlash(path))
			if function.Body == nil {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "Plan" {
					callsPlan = append(callsPlan, filepath.ToSlash(path))
				}
				return true
			})
		}
	})
	if len(homes) == 0 {
		t.Fatal("WhatItAdds n'existe plus : « ce que ça ajoute » se demande au plan d'apply")
	}
	for _, home := range homes {
		if !strings.Contains(home, "internal/view/manifest/") {
			t.Errorf("%s : « ce que ça ajoute » se calcule dans internal/view/manifest, à côté du plan d'apply", home)
		}
	}
	if len(callsPlan) == 0 {
		t.Errorf("WhatItAdds n'appelle pas Plan : il refait le calcul à côté du plan d'apply au lieu de le lui demander")
	}
}

// Les handlers de lecture du catalogue lisent, appellent, répondent : aucun
// appel qui écrit (« rien n'est écrit »). Heuristique : le nom de la méthode
// appelée. Le test qui compte est TestCatalogDetailChangesNoTable. L'installation
// (api_catalog_install.go) écrit : elle n'est pas lue ici.
func TestCatalogHandlersCallNothingThatWrites(t *testing.T) {
	writing := regexp.MustCompile(`^(Insert|Create|Update|Delete|Record|Save|Write|Put|Apply|Sync|Touch|Set|Import|Declare|Install|Enqueue|Submit)`)
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		if !strings.HasSuffix(filepath.ToSlash(path), "internal/edge/server/api_catalog_read.go") {
			return
		}
		checked++
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			if selector, ok := call.Fun.(*ast.SelectorExpr); ok && writing.MatchString(selector.Sel.Name) {
				t.Errorf("%s : %s dans une route de lecture du catalogue", fileSet.Position(call.Pos()), selector.Sel.Name)
			}
			return true
		})
	})
	if checked == 0 {
		t.Fatal("api_catalog_read.go n'existe plus : les routes de lecture du catalogue y sont")
	}
}
