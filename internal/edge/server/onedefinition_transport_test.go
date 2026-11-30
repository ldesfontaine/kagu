package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// T07-03 (X-19) : un client HTTP gardé s'écrit une fois, dans egress.Client.
// Hors d'egress, de dockerapi et du canal local (transportHomes), un
// `&http.Transport{` se déclare dans oneDefinitionExceptions, avec sa raison.

// transportsOutsideTheirHome rend, par fichier du module, les `&http.Transport{`
// écrits hors de leur maison.
func transportsOutsideTheirHome(t *testing.T) map[string]int {
	t.Helper()
	var found []string
	checked := 0
	forEachGoFile(t, moduleRoot(), false, func(path string, fileSet *token.FileSet, file *ast.File) {
		checked++
		if !isUnder(path, transportHomes...) {
			found = append(found, handBuiltTransports(fileSet, file)...)
		}
	})
	if checked == 0 {
		t.Fatal("no source file seen: the guard no longer sees the code")
	}
	return perFile(found)
}

func TestOneDefinition_HTTPTransportsLiveInEgress(t *testing.T) {
	for relative, count := range transportsOutsideTheirHome(t) {
		reason, excepted := oneDefinitionExceptions[relative]
		switch {
		case !excepted:
			t.Errorf("%s : %d `&http.Transport{` hors d'egress ; un client gardé s'écrit egress.Client(timeout, Options{…}), sinon une exception dans oneDefinitionExceptions, avec sa raison", relative, count)
		case strings.TrimSpace(reason) == "":
			t.Errorf("%s : l'exception n'a pas de raison", relative)
		}
	}
}

// Les clients gardés de X-19 appellent egress.Client : aucun n'a d'exception,
// aucun ne garde son transport. mcpcheck part avec T11-21 (#578) : son
// absence ne fait pas échouer.
func TestOneDefinition_GuardedClientsCallEgressClient(t *testing.T) {
	callers := []string{
		"internal/domain/alert/notifier.go",
		"internal/kit/registry/client.go",
		"internal/fact/lifecycle/source.go",
		"internal/fact/probe/check.go",
		"internal/kit/mcpcheck/mcpcheck.go",
	}
	outside := transportsOutsideTheirHome(t)
	for _, relative := range callers {
		path := filepath.Join(moduleRoot(), filepath.FromSlash(relative))
		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
		if err != nil {
			if relative == "internal/kit/mcpcheck/mcpcheck.go" {
				continue
			}
			t.Fatal(err)
		}
		if _, excepted := oneDefinitionExceptions[relative]; excepted {
			t.Errorf("%s : un client de X-19 n'a pas d'exception", relative)
		}
		if outside[relative] != 0 {
			t.Errorf("%s : écrit encore son `&http.Transport{`", relative)
		}
		if !callsEgressClient(file) {
			t.Errorf("%s : n'appelle pas egress.Client", relative)
		}
	}
}

func callsEgressClient(file *ast.File) bool {
	called := false
	ast.Inspect(file, func(node ast.Node) bool {
		if _, ok := isSelectorCall(node, "egress", "Client"); ok {
			called = true
		}
		return !called
	})
	return called
}

// Q-T07-03-1 (a) : exactement quatre exceptions, deux jusqu'à T18-01, deux
// définitives. T18-01 retire les deux premières ET cette entrée de la liste
// ci-dessous (et ce test, quand il n'y a plus de provisoire).
func TestOneDefinition_TransportExceptionsAreTheFourDeclared(t *testing.T) {
	provisional := []string{
		"internal/fact/firewall/opnsense/client.go",
		"internal/domain/proxmox/client.go",
	}
	definitive := []string{
		"internal/edge/agent/proxmox_api.go",
		"internal/edge/agent/restic_target.go",
	}
	outside := transportsOutsideTheirHome(t)
	var excepted []string
	for relative := range outside {
		if _, ok := oneDefinitionExceptions[relative]; ok {
			excepted = append(excepted, relative)
		}
	}
	sort.Strings(excepted)
	want := append(append([]string{}, definitive...), provisional...)
	sort.Strings(want)
	if strings.Join(excepted, "\n") != strings.Join(want, "\n") {
		t.Errorf("exceptions de transport :\n%s\nattendues :\n%s", strings.Join(excepted, "\n"), strings.Join(want, "\n"))
	}
	for _, relative := range provisional {
		if !strings.Contains(oneDefinitionExceptions[relative], "T18-01") {
			t.Errorf("%s : la raison doit dire « jusqu'à T18-01 »", relative)
		}
	}
	for _, relative := range definitive {
		reason := oneDefinitionExceptions[relative]
		if reason == "" || strings.Contains(reason, "T18-01") {
			t.Errorf("%s : la raison définitive dit le TLS épinglé, pas T18-01 (%q)", relative, reason)
		}
	}
}
