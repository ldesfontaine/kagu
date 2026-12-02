package server

import (
	"go/ast"
	"go/parser"
	"go/token"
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
	for _, name := range []string{"apiTokenRoutes", "tokenAccessOf", "isBeforeSignInRoute", "grantsAuthority", "mux", "verbHandler"} {
		if !access[name] {
			t.Errorf("%s doit vivre dans route_access.go", name)
		}
		if tree[name] || middleware[name] {
			t.Errorf("%s est aussi défini hors de route_access.go", name)
		}
	}
}
