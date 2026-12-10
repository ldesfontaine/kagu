package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/view/attention"
)

// T07-04 : les routes et la liste « à traiter » du verdict d'adresse (D5 §5 et
// §8, G1 R-G1-11). « Vérifier » est une lecture par POST, fermée aux jetons
// jusqu'au registre des lectures (ARB-28) ; le banc impose le verdict au moteur
// (api_addresses_bench_test.go).

const checkRoute = "/api/directory/services/{id}/addresses/actions/check"

func checkPath(serviceID string) string {
	return strings.Replace(checkRoute, "{id}", serviceID, 1)
}

func (ts *testServer) seedWikiService(t *testing.T) string {
	t.Helper()
	ts.enroll(t, "vps-paris-1", remoteID)
	return ts.seedDirectory(t)
}

// « Vérifier » est une lecture : elle ne change rien, un jeton en lecture la
// joue, et elle est inscrite comme lecture (niveau 0), jamais comme verbe du
// registre (A4).
func TestR_D5_7_AReadTokenRelaunchesTheVerdict(t *testing.T) {
	t.Skip("T11-02 : la lecture service.address.check est au registre, fermée aux jetons tant que le texte reçu de la sonde n'est pas marqué (R-A4-15, ARB-28)")
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	addressID := server.seedAddress(t, serviceID, "wiki.example.org", goodStub)
	bearer := server.issueAPIToken(t, "lecteur")

	got := callBearerWith(server.Server, http.MethodPost, checkPath(serviceID), bearer, "")

	if got.Code != http.StatusOK {
		t.Fatalf("un jeton en lecture : %d %s, 200 attendu", got.Code, got.Body.String())
	}
	var response struct {
		Addresses []struct {
			ID      string `json:"id"`
			Host    string `json:"host"`
			Verdict struct {
				Name        json.RawMessage `json:"name"`
				Certificate json.RawMessage `json:"certificate"`
				Answer      json.RawMessage `json:"answer"`
			} `json:"verdict"`
		} `json:"addresses"`
	}
	decodeAPI(t, got, &response)
	if len(response.Addresses) != 1 || response.Addresses[0].ID != addressID {
		t.Fatalf("adresses %+v", response.Addresses)
	}
	verdict := response.Addresses[0].Verdict
	if len(verdict.Name) == 0 || len(verdict.Certificate) == 0 || len(verdict.Answer) == 0 {
		t.Errorf("les trois lignes du verdict (R-ADR-4) : %s", got.Body.String())
	}
}

func TestR_D5_7_TheCheckRouteIsAReadNeverAVerb(t *testing.T) {
	if found := func() bool { _, ok := verb.Default.ByRoute("POST " + checkRoute); return ok }(); found {
		t.Errorf("POST %s est au registre des verbes : « Vérifier » est une lecture de niveau 0 (service.address.check), pas un geste", checkRoute)
	}
	served := false
	for _, route := range newTestServer(t).routes() {
		served = served || route.method == http.MethodPost && route.pattern == checkRoute
	}
	if !served {
		t.Errorf("POST %s n'est pas une route du serveur", checkRoute)
	}
}

// « Vérifier » est fermée aux jetons avec ses voisines : la route de
// déploiement du même service l'est aussi (ARB-28, liste blanche).
func TestR_D5_7_OpeningTheCheckDoesNotOpenTheNeighbours(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	bearer := server.issueAPIToken(t, "lecteur")

	for _, route := range []string{
		"POST " + checkPath(serviceID),
		"POST /api/directory/services/" + serviceID + "/actions/deploy",
		"POST /api/directory/services/" + serviceID + "/actions/redeploy",
		"DELETE /api/directory/services/" + serviceID,
	} {
		method, path, _ := strings.Cut(route, " ")
		if got := callBearerWith(server.Server, method, path, bearer, ""); got.Code != http.StatusForbidden {
			t.Errorf("%s : %d %s, 403 attendu", route, got.Code, got.Body.String())
		}
	}
}

func TestR_D5_7_TheCheckRouteNeedsASession(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	request := httptest.NewRequest(http.MethodPost, checkPath(serviceID), nil)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set(anonymousHeader, "1")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("sans session ni jeton : %d, 401 attendu", recorder.Code)
	}
}

func TestR_D5_7_TheCheckOfAnUnknownServiceIsNotFound(t *testing.T) {
	server := newTestServer(t)
	if got := callAPI(server.Server, http.MethodPost, checkPath("inconnu"), nil); got.Code != http.StatusNotFound {
		t.Errorf("service inconnu : %d %s, 404 attendu", got.Code, got.Body.String())
	}
}

// Une règle, un côté : le verdict se lit sur la fiche du service, toujours
// sous forme de tableau (un service sans adresse n'en a pas : [], jamais null).
func TestR_D5_7_AServiceWithoutAddressRendersAnEmptyList(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)

	got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	var fields map[string]json.RawMessage
	decodeAPI(t, got, &fields)
	if string(fields["addresses"]) != "[]" {
		t.Errorf("addresses = %s, [] attendu", fields["addresses"])
	}
}

func TestR_D5_7_TheServiceSheetCarriesTheVerdictOfEachAddress(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	server.seedAddress(t, serviceID, "wiki.example.org", goodStub)

	got := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID, nil)
	var sheet struct {
		Addresses []struct {
			Host    string          `json:"host"`
			Path    string          `json:"path"`
			Kind    string          `json:"kind"`
			Tone    string          `json:"tone"`
			Verdict json.RawMessage `json:"verdict"`
		} `json:"addresses"`
	}
	decodeAPI(t, got, &sheet)
	if len(sheet.Addresses) != 1 {
		t.Fatalf("adresses %s", got.Body.String())
	}
	address := sheet.Addresses[0]
	if address.Tone != "ok" {
		t.Errorf("ton %q, celui de la pire ligne rendu par le serveur attendu", address.Tone)
	}
	if address.Host != "wiki.example.org" || address.Path != "/" || address.Kind != "checked" || len(address.Verdict) == 0 {
		t.Errorf("adresse %+v", address)
	}
}

// Lue par jeton, la raison d'un échec de sonde est un texte de tiers : elle
// sort sous {"untrusted": true, "source": "probe_response", "why", "text"},
// nettoyée ; nulle part ailleurs le texte brut n'apparaît (R-GESTE-7).
func TestR_D5_7_WhatTheProbeReceivedIsMarkedUntrustedForAToken(t *testing.T) {
	t.Skip("T11-02 : la forme marquée et ses sources naissent ensemble ; d'ici là, aucune route ouverte aux jetons ne porte ce texte (TestR_D5_7_WhatTheProbeReceivedReachesNoTokenRoute, ARB-28)")
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	server.seedAddress(t, serviceID, "wiki.example.org", stubVerdict{
		Name:        goodLine,
		Certificate: goodLine,
		Answer:      stubLine{Tone: "danger", Reason: "status", Received: witness},
	})
	bearer := server.issueAPIToken(t, "lecteur")

	got := callBearerWith(server.Server, http.MethodPost, checkPath(serviceID), bearer, "")
	if got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	var tree any
	decodeAPI(t, got, &tree)

	marked := 0
	walkJSONForTiers(tree, false, func(path string, value string, insideMarked bool) {
		if strings.Contains(value, "WITNESS-PROBE-TEXT") && !insideMarked {
			t.Errorf("le texte du tiers sort sans marque, à %s : %q", path, value)
		}
	}, func(object map[string]any) {
		if object["source"] != "probe_response" {
			return
		}
		marked++
		if object["untrusted"] != true {
			t.Errorf("source probe_response sans untrusted: true : %v", object)
		}
		why, _ := object["why"].(string)
		text, _ := object["text"].(string)
		if why == "" || strings.Contains(why, "WITNESS") {
			t.Errorf("why %q : une phrase du catalogue, jamais composée à partir du texte", why)
		}
		if strings.ContainsRune(text, '‮') {
			t.Errorf("le caractère de sens d'écriture a survécu dans text : %q", text)
		}
	})
	if marked != 1 {
		t.Errorf("%d objet(s) marqué(s) probe_response, un attendu : %s", marked, got.Body.String())
	}
}

// walkJSONForTiers parcourt un JSON décodé : visitString voit chaque chaîne et dit si
// elle est dans un objet marqué non fiable ; visitObject voit chaque objet.
func walkJSONForTiers(node any, insideMarked bool, visitString func(path, value string, insideMarked bool), visitObject func(map[string]any)) {
	var walk func(path string, node any, insideMarked bool)
	walk = func(path string, node any, insideMarked bool) {
		switch value := node.(type) {
		case map[string]any:
			visitObject(value)
			marked := insideMarked || value["untrusted"] == true
			for key, child := range value {
				walk(path+"."+key, child, marked)
			}
		case []any:
			for index, child := range value {
				walk(path+"[]"+string(rune('0'+index%10)), child, insideMarked)
			}
		case string:
			visitString(path, value, insideMarked)
		}
	}
	walk("$", node, insideMarked)
}

// Le texte que la sonde a reçu (le sujet du certificat présenté) n'atteint
// aucune route qu'un jeton lit, ni l'audit, ni les alertes : la marque est à
// T11-02, d'ici là le texte ne va nulle part où un jeton lit (R-GESTE-7,
// ARB-28). La personne, elle, le lit sur la fiche.
func TestR_D5_7_WhatTheProbeReceivedReachesNoTokenRoute(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	server.seedAddress(t, serviceID, "wiki.example.org", stubVerdict{
		Name: goodLine, Certificate: goodLine,
		Answer: stubLine{Tone: "danger", Reason: "status", Received: witness},
	})
	bearer := server.issueAPIToken(t, "lecteur")

	// Témoin : « Vérifier » rend le texte à la personne ; sans lui, le test ne prouve rien.
	checked := callAPI(server.Server, http.MethodPost, checkPath(serviceID), nil)
	if checked.Code != http.StatusOK || !strings.Contains(checked.Body.String(), "WITNESS-PROBE-TEXT") {
		t.Fatalf("la personne ne lit pas le texte reçu : %d %s", checked.Code, checked.Body.String())
	}
	if sheet := callAPI(server.Server, http.MethodGet, "/api/directory/services/"+serviceID, nil); !strings.Contains(sheet.Body.String(), "WITNESS-PROBE-TEXT") {
		t.Fatalf("la fiche ne porte pas le texte reçu : %s", sheet.Body.String())
	}

	for _, route := range openReadRouteKeys() {
		method, pattern, _ := strings.Cut(route, " ")
		if strings.Contains(pattern, "{") {
			continue
		}
		got := callBearerWith(server.Server, method, pattern, bearer, "")
		if strings.Contains(got.Body.String(), "WITNESS-PROBE-TEXT") {
			t.Errorf("%s porte le texte reçu de la sonde : %s", route, got.Body.String())
		}
	}
	// La fiche, la liste des services et « Vérifier » : un jeton n'y lit pas le verdict.
	for _, route := range []string{"GET /api/directory/services/" + serviceID, "POST " + checkPath(serviceID)} {
		method, path, _ := strings.Cut(route, " ")
		if got := callBearerWith(server.Server, method, path, bearer, ""); got.Code != http.StatusForbidden || strings.Contains(got.Body.String(), "WITNESS") {
			t.Errorf("%s : %d %s, 403 sans le texte attendu", route, got.Code, got.Body.String())
		}
	}
}

// La liste des services, que les jetons lisent, ne porte pas les adresses : le
// verdict n'existe que dans la fiche (ARB-28).
func TestR_D5_7_TheServiceListCarriesNoAddress(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	server.seedAddress(t, serviceID, "wiki.example.org", goodStub)

	got := callAPI(server.Server, http.MethodGet, "/api/directory/services", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), "addresses") || strings.Contains(got.Body.String(), "wiki.example.org") {
		t.Errorf("la liste porte les adresses : %s", got.Body.String())
	}
}

// La liste « à traiter » (G1 R-G1-11) : une adresse au verdict mauvais est une
// ligne du genre address_bad, une seule par adresse ; un avertissement (nom
// ailleurs, orange) n'en est pas une, et une adresse bonne non plus.
func TestAttention_ABadVerdictIsAnAddressBadLine(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	bad := server.seedAddress(t, serviceID, "wiki.example.org", stubVerdict{
		Name: goodLine, Certificate: stubLine{Tone: "danger", Reason: "expired"}, Answer: goodLine,
	})
	server.seedAddress(t, serviceID, "ok.example.org", goodStub)
	server.seedAddress(t, serviceID, "box.example.org", stubVerdict{
		Name: stubLine{Tone: "warn", Reason: "elsewhere"}, Certificate: goodLine, Answer: goodLine,
	})

	var lines []attentionLineJSON
	for _, line := range server.attentionLines(t) {
		if line.Kind == "address_bad" {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("%d ligne(s) address_bad, une attendue : %+v", len(lines), lines)
	}
	if lines[0].Object.ID != bad || lines[0].Object.Name == "" || lines[0].Screen == "" || lines[0].Since.IsZero() {
		t.Errorf("ligne %+v : l'adresse mauvaise, son nom, depuis quand, et l'écran du geste attendus", lines[0])
	}
}

// Le genre est déclaré par attention.Define, comme les autres ; son libellé
// est « attention.kind_address_bad » et parle d'adresse (R-D5-10).
func TestR_D5_10_TheAttentionKindIsDefinedAndSaysAddress(t *testing.T) {
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"address_bad", "address_unmigrated", "address_on_interface"} {
		if !containsKind(attention.Kinds(), kind) {
			t.Errorf("attention.Define(%q) n'est pas posé", kind)
		}
		key := "attention.kind_" + kind
		for _, code := range lang.Codes() {
			if label := catalogs[code].Get(key); strings.HasPrefix(label, "[") {
				t.Errorf("%s : libellé de %s manquant", code, key)
			}
		}
		if label := catalogs[lang.Default].Get(key); !strings.Contains(strings.ToLower(label), "adresse") || strings.Contains(strings.ToLower(label), "publication") {
			t.Errorf("libellé %q : l'objet s'appelle « Adresse », jamais « Publication » (R-D5-10)", label)
		}
	}
}

func containsKind(kinds []attention.Kind, name string) bool {
	for _, kind := range kinds {
		if string(kind) == name {
			return true
		}
	}
	return false
}

// Le doublon de public_url (D5 §5) : un service dont la public_url n'a pas pris
// d'adresse est une ligne « à traiter » du genre address_unmigrated, dont l'objet
// est le service ; la ligne s'éteint quand une adresse reprend la public_url.
func TestAttention_AnUnmigratedPublicURLIsAnAddressUnmigratedLine(t *testing.T) {
	server := newTestServer(t)
	serviceID := server.seedWikiService(t)
	// Une public_url d'avant la 065, qu'aucune adresse ne reprend.
	storetest.SetLegacyPublicURL(t, server.state, serviceID, "https://cloud.example.org")
	unmigrated := func() []attentionLineJSON {
		var lines []attentionLineJSON
		for _, line := range server.attentionLines(t) {
			if line.Kind == "address_unmigrated" {
				lines = append(lines, line)
			}
		}
		return lines
	}

	lines := unmigrated()
	if len(lines) != 1 || lines[0].Object.Type != "service" || lines[0].Object.ID != serviceID || lines[0].Screen == "" {
		t.Fatalf("lignes address_unmigrated %+v, le service attendu", lines)
	}

	server.seedAddress(t, serviceID, "cloud.example.org", goodStub)
	if lines := unmigrated(); len(lines) != 0 {
		t.Errorf("la ligne ne s'éteint pas quand l'adresse existe : %+v", lines)
	}
}
