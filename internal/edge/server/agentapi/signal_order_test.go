package agentapi

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// recordSignal écrit les sections dans l'ordre du protocole : un agent lit
// la première refusée (firstRejected) dans cet ordre. La garde lit le source
// et compare la suite des keep(agentwire.Section…) à agentwire.SignalSections.
const wireSource = "../../../wire/agentwire/wire.go"

// sectionValues lit les constantes Section… du protocole : nom -> valeur.
func sectionValues(t *testing.T, source any) map[string]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), wireSource, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 || len(spec.Values) != 1 {
			return true
		}
		literal, ok := spec.Values[0].(*ast.BasicLit)
		if ok && literal.Kind == token.STRING {
			value, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			values[spec.Names[0].Name] = value
		}
		return true
	})
	return values
}

// keptSections rend les sections des appels keep de recordSignal, dans
// l'ordre du source.
func keptSections(t *testing.T, source any) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "agent.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	values := sectionValues(t, nil)
	var kept []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Name.Name != "recordSignal" {
			continue
		}
		ast.Inspect(function.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			callee, ok := call.Fun.(*ast.Ident)
			if !ok || callee.Name != "keep" {
				return true
			}
			selector, ok := call.Args[0].(*ast.SelectorExpr)
			if !ok {
				t.Fatalf("keep without agentwire.Section… as first argument")
			}
			kept = append(kept, values[selector.Sel.Name])
			return true
		})
	}
	return kept
}

func TestSignalSections_RecordSignalKeepsProtocolOrder(t *testing.T) {
	kept := keptSections(t, nil)
	if want := agentwire.SignalSections(); !slices.Equal(kept, want) {
		t.Errorf("recordSignal keeps\n %v\nwant, in order\n %v", kept, want)
	}
}

// keepSource écrit un recordSignal dont les keep suivent les sections données.
func keepSource(t *testing.T, sections []string) string {
	t.Helper()
	nameOf := map[string]string{}
	for name, value := range sectionValues(t, nil) {
		nameOf[value] = name
	}
	source := "package agentapi\nfunc (h *Handler) recordSignal() {\n"
	for _, section := range sections {
		name, ok := nameOf[section]
		if !ok {
			t.Fatalf("no Section constant for %q", section)
		}
		source += "\tkeep(agentwire." + name + ", nil)\n"
	}
	return source + "}"
}

// La garde est rouge quand deux keep sont permutés ou qu'une section manque.
// Le témoin permuté porte les douze sections : seul l'ordre le distingue.
func TestSignalSections_GuardSeesSwapsAndMissingKeeps(t *testing.T) {
	protocol := agentwire.SignalSections()
	if got := keptSections(t, keepSource(t, protocol)); !slices.Equal(got, protocol) {
		t.Fatalf("the full witness is not accepted: %v", got)
	}
	swapped := slices.Clone(protocol)
	swapped[0], swapped[1] = swapped[1], swapped[0]
	missing := protocol[:len(protocol)-1]
	for name, sections := range map[string][]string{"swapped": swapped, "missing": missing} {
		if slices.Equal(keptSections(t, keepSource(t, sections)), protocol) {
			t.Errorf("%s: the guard accepts it", name)
		}
	}
}
