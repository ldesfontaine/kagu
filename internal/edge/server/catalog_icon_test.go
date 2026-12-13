package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PREP T08-04 : R-D6-15, critère 10. L'icône d'un modèle est servie par Kagu
// (aucun site tiers), avec son type exact, `nosniff` et
// `Content-Security-Policy: default-src 'none'; sandbox` : ouverte seule dans
// un onglet, elle n'exécute rien. Piège du ticket : la servir sous la CSP de
// l'interface (securityHeaders, headers.go:61-79, la pose sur toute réponse).
// La route est proposée : GET /api/catalog/{name}/icon (PREP-T08-04.md §3).

const iconPolicyWanted = "default-src 'none'; sandbox"

// scriptedSVG est le témoin du critère : un SVG officiel qui porte un script.
// Servi seul sous la CSP de l'interface, il s'exécuterait ; ici, rien.
var scriptedSVG = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><script>fetch("/api/auth/state")</script><rect width="64" height="64"/></svg>`)

// onePixelPNG : la signature PNG et un IHDR minimal suffisent à ces tests ;
// le serveur ne décode pas l'image (le type vient de la ligne du catalogue).
var onePixelPNG = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 64)...)

func (ts *testServer) openIcon(name string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/catalog/"+name+"/icon", nil)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	ts.Server.ServeHTTP(recorder, request)
	return recorder
}

// R-D6-15 (critère 10) : l'icône ouverte seule répond avec la politique de
// l'icône, et elle seule : une seule valeur de Content-Security-Policy, celle
// de l'icône, jamais celle de l'interface ; `nosniff` ; le type exact ; les
// octets tels qu'ils sont rangés (sans modification, ni forme ni couleur).
func TestR_D6_15_AnIconOpenedAloneAnswersWithItsOwnPolicyAndNosniff(t *testing.T) {
	for label, icon := range map[string]struct {
		bytes []byte
		kind  string
	}{
		"an official svg that carries a script": {scriptedSVG, "image/svg+xml"},
		"an official png":                       {onePixelPNG, "image/png"},
	} {
		ts := newAssistantBench(t)
		model := wordpressModel()
		model.Icon, model.IconType = icon.bytes, icon.kind
		ts.seedAssistantModel(t, model)

		got := ts.openIcon("wordpress")

		if got.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", label, got.Code, got.Body.String())
		}
		if policies := got.Header().Values("Content-Security-Policy"); len(policies) != 1 || policies[0] != iconPolicyWanted {
			t.Errorf("%s: Content-Security-Policy %q, want exactly %q", label, policies, iconPolicyWanted)
		}
		if got.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options %q", label, got.Header().Get("X-Content-Type-Options"))
		}
		if got.Header().Get("Content-Type") != icon.kind {
			t.Errorf("%s: Content-Type %q, want exactly %q", label, got.Header().Get("Content-Type"), icon.kind)
		}
		if !bytes.Equal(got.Body.Bytes(), icon.bytes) {
			t.Errorf("%s: the bytes served are not the bytes kept", label)
		}
	}
}

// Le type vient de la ligne du catalogue, jamais du nom ni de ce que la
// requête demande : un en-tête Accept de page ne change ni le type ni la
// politique ; une extension ou un suffixe dans le nom n'ouvre rien.
func TestR_D6_15_TheTypeComesFromTheModelNotFromTheRequest(t *testing.T) {
	ts := newAssistantBench(t)
	model := wordpressModel()
	model.Icon, model.IconType = scriptedSVG, "image/svg+xml"
	ts.seedAssistantModel(t, model)

	for _, got := range []*httptest.ResponseRecorder{
		ts.openIcon("wordpress", "Accept", "text/html"),
		ts.openIcon("wordpress", "Accept", "*/*", "Sec-Fetch-Dest", "document", "Sec-Fetch-Mode", "navigate"),
	} {
		if got.Header().Get("Content-Type") != "image/svg+xml" || got.Header().Get("Content-Security-Policy") != iconPolicyWanted {
			t.Errorf("headers %v: the request changed the answer", got.Header())
		}
	}
	for _, name := range []string{"wordpress.svg", "wordpress%2f..%2f..%2fetc", "..", "%2e%2e", "Wordpress", strings.Repeat("a", 200)} {
		if got := ts.openIcon(name); got.Code == http.StatusOK {
			t.Errorf("%q: %d, a hostile name opens an icon", name, got.Code)
		}
	}
}

// Sans icône (ou modèle inconnu) : 404, la tuile garde l'initiale. Le corps
// d'une erreur ne porte pas la politique de l'icône (c'est du JSON de l'API).
func TestR_D6_15_AModelWithoutAnIconAnswersNotFound(t *testing.T) {
	ts := newAssistantBench(t)
	ts.seedAssistantModel(t, wordpressModel())

	for _, name := range []string{"wordpress", "inconnu"} {
		if got := ts.openIcon(name); got.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s, want 404", name, got.Code, got.Body.String())
		}
	}
}

// L'icône est une réponse de l'opérateur, comme la grille : sans session, rien
// (l'image se charge par <img>, avec le cookie de l'onglet).
func TestR_D6_15_AnIconIsNotOpenToAnonymous(t *testing.T) {
	ts := newAssistantBench(t)
	model := wordpressModel()
	model.Icon, model.IconType = onePixelPNG, "image/png"
	ts.seedAssistantModel(t, model)

	got := ts.openIcon("wordpress", anonymousHeader, "1")

	if got.Code == http.StatusOK || bytes.Contains(got.Body.Bytes(), []byte("PNG")) {
		t.Fatalf("%d: an anonymous visitor reads an icon", got.Code)
	}
}

// R-D6-15, critère 10 : la grille et la fiche donnent l'icône par une adresse
// relative à l'interface : aucune requête vers un autre hôte.
func TestR_D6_15_TheGridPointsToTheIconOnTheInterfaceHostOnly(t *testing.T) {
	ts := newAssistantBench(t)
	model := wordpressModel()
	model.Icon, model.IconType = onePixelPNG, "image/png"
	ts.seedAssistantModel(t, model)

	got := callAPI(ts.Server, http.MethodGet, "/api/catalog", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("grid: %d %s", got.Code, got.Body.String())
	}
	var grid struct {
		Models []struct {
			Name string `json:"name"`
			Icon string `json:"icon"`
		} `json:"models"`
	}
	decodeAPI(t, got, &grid)
	for _, card := range grid.Models {
		if card.Name == "wordpress" && card.Icon != "/api/catalog/wordpress/icon" {
			t.Errorf("icon %q, want the path on the interface host", card.Icon)
		}
		if strings.Contains(card.Icon, "//") || strings.Contains(card.Icon, ":") {
			t.Errorf("icon %q names another host", card.Icon)
		}
	}
}
