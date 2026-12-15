package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

func frenchCatalog(t *testing.T) lang.Catalog {
	t.Helper()
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	return catalogs.For(lang.French)
}

func decodeTree(t *testing.T, text string) any {
	t.Helper()
	var tree any
	if err := json.Unmarshal([]byte(text), &tree); err != nil {
		t.Fatal(err)
	}
	return tree
}

// Le chemin d'un champ de tiers dit où est le texte : une clé, un tableau
// (« [] »), toute clé d'une table (« * »). Ce que le chemin ne nomme pas reste
// tel quel, comme ce qui n'est pas un texte.
func TestMarkField_MarksOnlyWhatThePathNames(t *testing.T) {
	catalog := frenchCatalog(t)
	tree := decodeTree(t, `{
		"runs": [{"id": "r1", "output": [{"line": "un\u0007deux", "stream": "stdout"}]}],
		"labels": ["a", "b"],
		"details": {"x": "texte", "y": "autre"},
		"missing": null,
		"count": 3
	}`)
	markField(tree, nil, tree, pathSegments("runs[].output[].line"), verb.ThirdPartyField{Source: untrusted.CommandOutput}, catalog)
	markField(tree, nil, tree, pathSegments("labels"), verb.ThirdPartyField{Source: untrusted.ContainerName}, catalog)
	markField(tree, nil, tree, pathSegments("details.*"), verb.ThirdPartyField{Source: untrusted.TokenDeclared}, catalog)
	markField(tree, nil, tree, pathSegments("missing"), verb.ThirdPartyField{Source: untrusted.HostName}, catalog)
	markField(tree, nil, tree, pathSegments("count"), verb.ThirdPartyField{Source: untrusted.HostName}, catalog)

	root := tree.(map[string]any)
	line := root["runs"].([]any)[0].(map[string]any)["output"].([]any)[0].(map[string]any)
	if line["stream"] != "stdout" {
		t.Errorf("a sibling field changed: %v", line["stream"])
	}
	wantLine := untrusted.Mark(untrusted.CommandOutput, "un\u0007deux", untrusted.CommandOutput.Limit(), catalog)
	if !reflect.DeepEqual(line["line"], wantLine) || wantLine.Text != "un�deux" {
		t.Errorf("line = %#v, want %#v with the control character replaced", line["line"], wantLine)
	}
	for index, text := range []string{"a", "b"} {
		got := root["labels"].([]any)[index]
		if want := untrusted.Mark(untrusted.ContainerName, text, untrusted.ContainerName.Limit(), catalog); !reflect.DeepEqual(got, want) {
			t.Errorf("label %d = %#v, want %#v", index, got, want)
		}
	}
	for key, text := range map[string]string{"x": "texte", "y": "autre"} {
		got := root["details"].(map[string]any)[key]
		if want := untrusted.Mark(untrusted.TokenDeclared, text, untrusted.TokenDeclared.Limit(), catalog); !reflect.DeepEqual(got, want) {
			t.Errorf("details.%s = %#v, want %#v", key, got, want)
		}
	}
	if root["missing"] != nil || root["count"] != json.Number("3") && root["count"] != float64(3) {
		t.Errorf("a null or a number was changed: %v %v", root["missing"], root["count"])
	}
}

func TestMarkField_ARootArrayHasItsPath(t *testing.T) {
	catalog := frenchCatalog(t)
	tree := decodeTree(t, `[{"name": "nas"}, {"name": "box"}]`)
	markField(tree, nil, tree, pathSegments("[].name"), verb.ThirdPartyField{Source: untrusted.LeaseName}, catalog)
	for index, text := range []string{"nas", "box"} {
		got := tree.([]any)[index].(map[string]any)["name"]
		if want := untrusted.Mark(untrusted.LeaseName, text, untrusted.LeaseName.Limit(), catalog); !reflect.DeepEqual(got, want) {
			t.Errorf("row %d = %#v, want %#v", index, got, want)
		}
	}
}

func TestPathSegments_SplitsKeysAndArrays(t *testing.T) {
	for path, want := range map[string][]string{
		"name":                  {"name"},
		"runs[].output[].line":  {"runs", "[]", "output", "[]", "line"},
		"[].name":               {"[]", "name"},
		"details.*":             {"details", "*"},
		"services[].units[]":    {"services", "[]", "units", "[]"},
		"object.name":           {"object", "name"},
		"events[].details.*":    {"events", "[]", "details", "*"},
		"containers[].labels[]": {"containers", "[]", "labels", "[]"},
	} {
		if got := pathSegments(path); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v, want %v", path, got, want)
		}
	}
}
