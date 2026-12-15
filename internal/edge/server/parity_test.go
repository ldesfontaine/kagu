package server

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// La parité UI / MCP a deux versants. Celui du front est
// web/src/api/parity.test.ts : chaque écriture que l'écran déclare existe, et
// chaque verbe a son geste. Celui-ci : chaque route d'écriture du serveur est
// appelée par l'écran, ou dit pourquoi elle ne l'est pas. Une route sans
// appelant est du code mort.

// Les routes d'écriture que l'écran n'appelle pas, chacune avec sa raison.
var writesWithoutScreen = map[string]string{
	"POST /api/manifest/plan":                                 "la commande `apply`, par la socket de commande ; l'écran ne montre que les passages",
	"POST /api/manifest/apply":                                "la commande `apply`, par la socket de commande",
	"POST /agent/enroll":                                      "l'agent, à l'enrôlement",
	"POST /agent/join/progress":                               "join, à chaque étape cochée, le jeton en en-tête (R-B1-11)",
	"POST /agent/signal":                                      "l'agent, à chaque signal",
	"POST /agent/logs/{request}":                              "l'agent, la réponse à une lecture de journaux",
	"PUT /agent/parcels/{parcel}/{name}":                      "l'agent, un colis qu'il produit",
	"POST /agent/relay/response/{id}":                         "l'agent d'une cible restic, la réponse de rest-server à une requête relayée",
	"PUT /api/machines/{id}/expected-ports/{proto}/{port}":    "« C'est attendu », sur l'onglet Exposition de la fiche machine : le bouton vient avec FIX-T1010-BOUTONS",
	"DELETE /api/machines/{id}/expected-ports/{proto}/{port}": "« Plus attendu », sur l'onglet Exposition de la fiche machine : le bouton vient avec FIX-T1010-BOUTONS",
	"POST /api/machines/{id}/exposure/accept-all":             "« Tout marquer attendu », sur l'onglet Exposition de la fiche machine : le bouton vient avec FIX-T1010-ACCEPTALL",
	"POST /mcp":                 "le point MCP n'a pas d'écran : un client MCP, muni d'un jeton, y envoie ses messages (R-G2-8)",
	"DELETE /mcp":               "le point MCP n'a pas d'écran : un client MCP y ferme sa session (R-G2-8)",
	"POST /ping/{token}":        "le ping d'une tâche, appelé par la tâche",
	"POST /ping/{token}/start":  "le ping d'une tâche, appelé par la tâche",
	"POST /ping/{token}/{code}": "le ping d'une tâche, appelé par la tâche",
}

var frontWritePattern = regexp.MustCompile(`"((?:POST|PUT|DELETE) /[^"]+)"`)

func TestRoutes_EveryWriteHasAScreenCallerOrAReason(t *testing.T) {
	source, err := os.ReadFile("../../../web/src/api/routes.ts")
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, match := range frontWritePattern.FindAllStringSubmatch(string(source), -1) {
		declared[match[1]] = true
	}
	if len(declared) == 0 {
		t.Fatal("routes.ts ne déclare aucune écriture : motif illisible ?")
	}

	registered := map[string]bool{}
	for _, route := range newTestServer(t).routes() {
		if route.method == http.MethodGet || route.method == anyMethod {
			continue
		}
		pattern := route.method + " " + route.pattern
		registered[pattern] = true
		_, withoutScreen := writesWithoutScreen[pattern]
		switch {
		case declared[pattern] && withoutScreen:
			t.Errorf("%s : appelée par l'écran, retirez-la de writesWithoutScreen", pattern)
		case !declared[pattern] && !withoutScreen:
			t.Errorf("%s : aucun appelant dans web/src/api/routes.ts, et aucune raison dans writesWithoutScreen", pattern)
		}
	}
	for pattern := range declared {
		if !registered[pattern] {
			t.Errorf("%s : déclarée par routes.ts, absente des routes du serveur", pattern)
		}
	}
	for pattern := range writesWithoutScreen {
		if !registered[pattern] {
			t.Errorf("%s : listée sans écran, mais absente des routes du serveur", pattern)
		}
	}
}

// Le registre est figé dans testdata/verbs.golden.json, indenté (une entrée
// par ligne : deux branches qui ajoutent un verbe ne se heurtent pas) : les
// verbes, avec le niveau de chacun, s'il est ouvert aux jetons et les champs de
// son corps, puis les lectures de niveau 0, avec leur route, si elles sont
// ouvertes aux jetons, et leur case (R-A4-2). Le front y lit les verbes (dans
// l'ordre du registre) pour prouver que chaque verbe ouvert aux jetons a son
// geste d'écran et que chaque champ d'un verbe à confirmer a son libellé, et
// les lectures pour prouver qu'elles sont des routes du serveur.
func TestVerbs_RegistryMatchesGoldenFile(t *testing.T) {
	type entry struct {
		ID      string   `json:"id"`
		Route   string   `json:"route"`
		Reverse string   `json:"reverse"`
		Level   int      `json:"level"`
		Token   bool     `json:"token"`
		Body    []string `json:"body"`
	}
	type readEntry struct {
		ID    string `json:"id"`
		Route string `json:"route"`
		Level int    `json:"level"`
		Token bool   `json:"token"`
		Box   bool   `json:"box"`
	}
	entries := []entry{}
	for _, offered := range verb.Default.All() {
		for _, route := range offered.Routes() {
			entries = append(entries, entry{route.ID, route.Route, route.Reverse, route.Level, route.Token, route.Body})
		}
	}
	reads := []readEntry{}
	for _, reading := range verb.Default.Readings() {
		reads = append(reads, readEntry{reading.ID, reading.Route, 0, reading.Token, reading.Box})
	}
	body, err := json.MarshalIndent(map[string]any{"verbs": entries, "reads": reads}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Compare(t, "testdata/verbs.golden.json", string(body)+"\n")
}

// FIX-GOLDEN-SESSION-LIGNE (ARB-271 §3) : les trois références du registre
// tiennent une entrée par ligne ; sur une seule ligne, deux branches qui
// ajoutent chacune un verbe se heurtent au rebase.
func TestR_FIX_GOLDEN_SESSION_LIGNE_RegistryGoldensAreIndented(t *testing.T) {
	const longestLine = 200
	for _, name := range []string{"verbs", "session", "api_tokens"} {
		content, err := os.ReadFile("testdata/" + name + ".golden.json") // #nosec G304 -- référence du test.
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
		if len(lines) < 10 {
			t.Errorf("%s: %d lignes, une référence indentée attendue", name, len(lines))
		}
		for number, line := range lines {
			if len(line) > longestLine {
				t.Errorf("%s ligne %d: %d octets, au plus %d", name, number+1, len(line), longestLine)
				break
			}
		}
	}
}
