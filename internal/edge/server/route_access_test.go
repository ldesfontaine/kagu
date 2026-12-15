package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

// R-SECU-LISTE-1 : les règles d'accès des routes vivent dans route_access.go,
// l'arbre dans routes.go. Un changement de l'arbre ne touche pas la liste
// des fichiers de sécurité.
func TestR_SECU_LISTE_1_AccessRulesLiveInRouteAccess(t *testing.T) {
	declaredIn := func(file string) map[string]bool {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, decl := range parsed.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				names[decl.Name.Name] = true
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if value, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range value.Names {
							names[name.Name] = true
						}
					}
				}
			}
		}
		return names
	}
	access, tree, middleware := declaredIn("route_access.go"), declaredIn("routes.go"), declaredIn("auth_middleware.go")
	for _, name := range []string{"tokenAccessOf", "isBeforeSignInRoute", "grantsAuthority", "mux", "verbHandler", "isOperatorStreamRoute", "guardedByOrigin"} {
		if !access[name] {
			t.Errorf("%s doit vivre dans route_access.go", name)
		}
		if tree[name] || middleware[name] {
			t.Errorf("%s est aussi défini hors de route_access.go", name)
		}
	}
}

// R-SECU-LISTE-1 : streamRoutes vit dans routes.go, mais l'ensemble des
// routes qui reçoivent la garde d'origine est une règle d'accès : il se fige
// ici. Retirer un flux de l'opérateur de streamRoutes, ou en ajouter un sans
// le lister, fait rougir.
func TestR_SECU_LISTE_1_OperatorStreamRoutesAreFrozen(t *testing.T) {
	var got []string
	for _, route := range newTestServer(t).routes() {
		if guardedByOrigin(route.method, route.pattern) {
			got = append(got, route.method+" "+route.pattern)
		}
	}
	slices.Sort(got)
	want := []string{
		anyMethod + " /mcp",
		anyMethod + " /mcp/",
		"DELETE /mcp",
		"GET /api/containers/{id}/logs/stream",
		"GET /api/events",
		"GET /mcp",
		"POST /mcp",
	}
	if !slices.Equal(got, want) {
		t.Errorf("routes gardées par l'origine du flux = %v, attendu %v", got, want)
	}
}
