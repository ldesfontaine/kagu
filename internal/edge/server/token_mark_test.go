package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// markedTexts parcourt la réponse d'une lecture : chaque objet marqué est
// vérifié (untrusted vrai, une source de la liste fermée, une phrase du
// catalogue qui ne contient jamais le texte, un texte sans caractère de
// contrôle), et chaque texte brut qui contient le témoin hors d'une marque
// est une faute. Elle rend, par source, les textes marqués qui le contiennent.
func markedTexts(t *testing.T, body, witness string) map[untrusted.Source][]string {
	t.Helper()
	var tree any
	if err := json.Unmarshal([]byte(body), &tree); err != nil {
		t.Fatalf("réponse illisible : %v\n%s", err, body)
	}
	found := map[untrusted.Source][]string{}
	catalog := frenchCatalog(t)
	walkJSONForTiers(tree, false, func(path, value string, insideMarked bool) {
		if strings.Contains(value, witness) && !insideMarked {
			t.Errorf("le texte du tiers %q sort sans marque, à %s", witness, path)
		}
	}, func(object map[string]any) {
		if object["untrusted"] != true {
			return
		}
		source := untrusted.Source(stringOf(object["source"]))
		if !source.IsKnown() {
			t.Errorf("source %q hors de la liste fermée : %v", source, object)
		}
		why, text := stringOf(object["why"]), stringOf(object["text"])
		if why == "" || strings.HasPrefix(why, "[") || strings.Contains(why, witness) || why != catalog.Get(source.WhyKey()) {
			t.Errorf("why %q : une phrase du catalogue, jamais composée à partir du texte", why)
		}
		if untrusted.HasControl(text) {
			t.Errorf("un caractère de contrôle ou de sens d'écriture a survécu dans %q", text)
		}
		if len(object) != 4 {
			t.Errorf("l'objet marqué porte autre chose que untrusted, source, why, text : %v", object)
		}
		if strings.Contains(text, witness) {
			found[source] = append(found[source], text)
		}
	})
	return found
}

func stringOf(value any) string {
	text, _ := value.(string)
	return text
}

// requireMarked : le témoin sort, dans la réponse, sous la source attendue,
// et nulle part ailleurs.
func requireMarked(t *testing.T, got *httptest.ResponseRecorder, witness string, source untrusted.Source) {
	t.Helper()
	if got.Code != 200 {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if marked := markedTexts(t, got.Body.String(), witness); len(marked[source]) == 0 {
		t.Errorf("le témoin %q ne sort sous aucune marque %s : %s", witness, source, got.Body.String())
	}
}

// plainJSON rend la réponse dont chaque objet marqué est remplacé par son
// texte, en JSON canonique : ce qu'un jeton lit une fois la marque ôtée. Les
// tests de forme (comptes, ordre, bornes) y lisent la structure d'une réponse
// sans la rejouer à chaque marque ; les tests de marque lisent la réponse brute.
func plainJSON(t *testing.T, body string) []byte {
	t.Helper()
	var tree any
	if err := json.Unmarshal([]byte(body), &tree); err != nil {
		t.Fatalf("réponse illisible : %v\n%s", err, body)
	}
	var unmark func(node any) any
	unmark = func(node any) any {
		switch value := node.(type) {
		case map[string]any:
			if value["untrusted"] == true {
				return value["text"]
			}
			for key, child := range value {
				value[key] = unmark(child)
			}
		case []any:
			for index, child := range value {
				value[index] = unmark(child)
			}
		}
		return node
	}
	plain, err := json.Marshal(unmark(tree))
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

// decodePlainAPI décode la réponse sans ses marques (plainJSON).
func decodePlainAPI(t *testing.T, recorder *httptest.ResponseRecorder, into any) {
	t.Helper()
	if err := json.Unmarshal(plainJSON(t, recorder.Body.String()), into); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
}
