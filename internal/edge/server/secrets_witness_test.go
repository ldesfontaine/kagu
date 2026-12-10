package server

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// witnessMarker est le texte que l'agent met à la place d'une valeur
// (`redactedText`, internal/edge/agent/docker.go).
const witnessMarker = "[.env]"

// maskAsTheAgent redit les six formes d'`envSecrets` et le remplacement de
// `redactText` (internal/edge/agent/docker.go) : elles sont non exportées dans
// edge/agent, et en sortir une fonction du code de production dépasse ce
// ticket. Le test de l'agent tient le masque ; ce banc tient où va la valeur.
func maskAsTheAgent(line string, values ...string) string {
	var forms []string
	for _, value := range values {
		quoted := strconv.Quote(value)
		for _, form := range []string{
			value,
			url.QueryEscape(value),
			url.PathEscape(value),
			base64.StdEncoding.EncodeToString([]byte(value)),
			base64.URLEncoding.EncodeToString([]byte(value)),
			quoted[1 : len(quoted)-1],
		} {
			if !slices.Contains(forms, form) {
				forms = append(forms, form)
			}
		}
	}
	slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) })
	for _, form := range forms {
		line = strings.ReplaceAll(line, form, witnessMarker)
	}
	return line
}

// La valeur témoin : posée par l'interface (« Poser et déployer »), jamais
// dans la déclaration. Elle porte « / », « + », « & », « = » et une espace :
// ses formes pour une URL et en base64 diffèrent de la forme en clair.
const (
	witnessName  = "D3_WITNESS_PASSWORD"
	witnessValue = "d3t/Zq+9&Wx=mR 4vK" // gitleaks:allow
)

// witnessForms rend ce que la recherche cherche : la forme en clair, pour une
// URL (requête et chemin), citée comme Compose la cite (%q), et en base64
// (standard et URL, trois alignements : la valeur citée au milieu d'un texte
// ne tombe pas toujours sur une frontière de trois octets). Le masque de
// l'agent n'en connaît que certaines (R-D3-9) ; la recherche en sait plus :
// elle cherche partout, le masque n'a que la sortie de Compose à tenir.
func witnessForms(value string) []string {
	quoted := strconv.Quote(value)
	forms := []string{value, url.QueryEscape(value), url.PathEscape(value), quoted[1 : len(quoted)-1], jsonText(value)}
	for offset := range 3 {
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			forms = append(forms, base64Core(encoding, offset, value))
		}
	}
	slices.Sort(forms)
	return slices.Compact(forms)
}

// jsonText est la valeur telle que l'API l'écrit dans un corps JSON : « & »
// y devient \u0026, et la forme en clair d'une réponse n'y serait pas vue.
func jsonText(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded[1 : len(encoded)-1])
}

// base64Core rend les caractères base64 de la valeur que le texte autour ne
// change pas : sans ceux qui mêlent ses bits à ceux d'un octet voisin.
func base64Core(encoding *base64.Encoding, offset int, value string) string {
	encoded := strings.TrimRight(encoding.EncodeToString([]byte(strings.Repeat("x", offset)+value)), "=")
	skipped := (offset*8 + 5) / 6
	return encoded[skipped : len(encoded)-1]
}

// findWitness dit où la valeur sort, sous quelle forme : « lieu (forme) ».
func findWitness(places map[string]string, value string) []string {
	var found []string
	for place, content := range places {
		for _, form := range witnessForms(value) {
			if strings.Contains(content, form) {
				found = append(found, fmt.Sprintf("%s (%q)", place, form))
			}
		}
	}
	sort.Strings(found)
	return found
}

// La recherche voit chaque forme, dans un texte qui la cite au milieu de
// n'importe quel octet voisin ; elle ne voit pas ce qui n'est pas la valeur.
func TestR_D3_7_TheSearchSeesEveryForm(t *testing.T) {
	cited := map[string]string{
		"clear":      "mot de passe " + witnessValue + " refusé",
		"query":      "postgres://app:" + url.QueryEscape(witnessValue) + "@db/app",
		"path":       "https://h/" + url.PathEscape(witnessValue) + "/x",
		"compose %q": "invalid line " + strconv.Quote(witnessValue),
		"json":       `{"line":"` + jsonText(witnessValue) + `"}`,
	}
	for before := range 3 {
		for after := range 3 {
			text := strings.Repeat("a", before) + witnessValue + strings.Repeat("b", after)
			cited[fmt.Sprintf("std %d/%d", before, after)] = base64.StdEncoding.EncodeToString([]byte(text))
			cited[fmt.Sprintf("url %d/%d", before, after)] = base64.URLEncoding.EncodeToString([]byte(text))
			cited[fmt.Sprintf("raw %d/%d", before, after)] = base64.RawStdEncoding.EncodeToString([]byte(text))
		}
	}
	for name, text := range cited {
		if found := findWitness(map[string]string{name: text}, witnessValue); len(found) == 0 {
			t.Errorf("the search does not see the value cited as %s: %q", name, text)
		}
	}
	innocent := map[string]string{"text": "Container nextcloud-app-1 Started " + base64.StdEncoding.EncodeToString([]byte("autre chose"))}
	if found := findWitness(innocent, witnessValue); len(found) != 0 {
		t.Errorf("the search sees a value in a text that has none: %v", found)
	}
}

// R-SEC-6 : la liste des tables vient de sqlite_master. Une table ajoutée
// demain est lue sans qu'on retouche le banc : ici, une table que aucune
// migration ne connaît.
func TestR_SEC_6_TheDumpReadsEveryTableOfTheSchema(t *testing.T) {
	root, _ := storetest.OpenWithStateDir(t)
	path := filepath.Join(root.Name(), brand.DatabaseFile)
	writer, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec(`CREATE TABLE added_tomorrow (note TEXT, raw BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(`INSERT INTO added_tomorrow VALUES (?, ?)`, "texte "+witnessValue, []byte(witnessValue)); err != nil {
		t.Fatal(err)
	}
	dump := testkit.DumpDatabase(t, root.Name())
	if !strings.Contains(dump, "added_tomorrow: texte "+witnessValue) || strings.Count(dump, "added_tomorrow: "+witnessValue) != 1 {
		t.Fatalf("the dump does not read a table added after the migrations (text and blob columns):\n%s", dump)
	}
	for _, table := range []string{"action_runs", "audit_events", "verb_requests"} {
		if !strings.Contains(dump, table+": ") && !tableIsEmpty(t, writer, table) {
			t.Errorf("the table %s is not in the dump", table)
		}
	}
}

func tableIsEmpty(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM "` + table + `"`).Scan(&count); err != nil {
		t.Fatalf("the table %s does not exist: %v", table, err)
	}
	return count == 0
}

// witnessAgent est l'agent de test : il lit le flux de la machine comme un
// agent, ouvre le secret scellé (storetest.OpenedOrder), tient le .env de la
// machine en mémoire, fait « citer » la valeur à un faux Compose, masque sa
// sortie comme l'agent et la rapporte par /agent/signal.
type witnessAgent struct {
	server  *testServer
	session *machine.Session
	// logs est le journal de l'agent de test : il note chaque ordre reçu, comme
	// l'agent réel (aucune valeur : P2 de PREP-T06-28.md).
	logs logBuffer

	mu sync.Mutex
	// wire est le texte de chaque événement tel qu'il voyage : le secret y est
	// scellé.
	wire []string
	// env est le .env de la machine : le seul lieu permis de la valeur.
	env map[string]string
	// answered compte les ordres rapportés.
	answered chan string
}

func startWitnessAgent(t *testing.T, server *testServer, session *machine.Session) *witnessAgent {
	t.Helper()
	agent := &witnessAgent{server: server, session: session, env: map[string]string{}, answered: make(chan string, 8)}
	logger := slog.New(slog.NewTextHandler(&agent.logs, nil))
	ctx := t.Context()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-session.Events():
				agent.receive(t, logger, event)
			}
		}
	}()
	return agent
}

func (a *witnessAgent) receive(t *testing.T, logger *slog.Logger, event machine.StreamEvent) {
	a.mu.Lock()
	a.wire = append(a.wire, event.Name+" "+string(event.Data))
	a.mu.Unlock()
	if event.Name != agentwire.EventOrder {
		return
	}
	signed, err := agentwire.DecodeSignedOrder(event.Data)
	if err != nil {
		return
	}
	a.mu.Lock()
	a.wire = append(a.wire, string(signed.Body))
	a.mu.Unlock()
	var body agentwire.OrderBody
	if json.Unmarshal(signed.Body, &body) != nil {
		return
	}
	opened, err := storetest.OpenedOrder(body)
	if err != nil {
		t.Errorf("the agent of the bench cannot open the secret: %v", err)
		return
	}
	logger.Info("order received", "kind", opened.Kind, "run_id", opened.RunID)
	a.applySecret(t, opened.Secret)
	a.reportCompose(t, opened)
}

// applySecret écrit dans le .env de la machine ce que l'ordre pose. La forme
// du secret est celle de T06-25 : { "set": { NOM: valeur } } (P3 de
// PREP-T06-25 ; R-SEC-2 : les clés du secret sont exactement `set`).
func (a *witnessAgent) applySecret(t *testing.T, secret json.RawMessage) {
	t.Helper()
	if len(secret) == 0 {
		return
	}
	var sealed struct {
		Set map[string]string `json:"set"`
	}
	if err := json.Unmarshal(secret, &sealed); err != nil {
		t.Errorf("the secret of the order is not { set }: %v", err)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for name, value := range sealed.Set {
		a.env[name] = value
	}
}

// reportCompose : le faux Compose cite la valeur de quatre façons (en clair,
// dans une URL, en base64, citée par %q), l'agent masque, le serveur reçoit.
func (a *witnessAgent) reportCompose(t *testing.T, order agentwire.OrderBody) {
	t.Helper()
	a.mu.Lock()
	var values []string
	for _, value := range a.env {
		values = append(values, value)
	}
	value := a.env[witnessName]
	a.mu.Unlock()
	var lines []string
	if value != "" {
		lines = []string{
			"error: password authentication failed for " + value,
			"postgres://app:" + url.QueryEscape(value) + "@db:5432/app",
			"Authorization: " + base64.StdEncoding.EncodeToString([]byte(value)),
			"invalid line: " + strconv.Quote(value),
		}
	}
	lines = append(lines, "Container nextcloud-app-1  Started")
	var output []agentwire.OutputLine
	for _, line := range lines {
		output = append(output, agentwire.OutputLine{Stream: "stderr", Line: maskAsTheAgent(line, values...)})
	}
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: order.RunID, State: agentwire.ActionSucceeded, Output: output}}}
	if got := a.server.agentPost(a.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Errorf("report: %d %s", got.Code, got.Body.String())
	}
	a.answered <- order.RunID
}

func (a *witnessAgent) wait(t *testing.T) {
	t.Helper()
	select {
	case <-a.answered:
	case <-time.After(30 * time.Second):
		t.Fatal("the agent of the bench received no order")
	}
}

func (a *witnessAgent) machineEnv() map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	copied := map[string]string{}
	for name, value := range a.env {
		copied[name] = value
	}
	return copied
}

func (a *witnessAgent) wireText() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Join(a.wire, "\n")
}

// valueWitnessBench : le serveur, un service Compose déclaré sur une machine qui a
// ses droits, et l'agent de test sur le flux de cette machine.
type valueWitnessBench struct {
	*testServer
	serviceID string
	agent     *witnessAgent
}

func newValueWitnessBench(t *testing.T) *valueWitnessBench {
	t.Helper()
	server := newTestServer(t)
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	return &valueWitnessBench{testServer: server, serviceID: id, agent: startWitnessAgent(t, server, session)}
}

func (b *valueWitnessBench) path(suffix string) string {
	return "/api/directory/services/" + b.serviceID + suffix
}

// putAndDeploy est « Poser et déployer » : la session de l'opérateur envoie
// la valeur, le serveur la scelle dans l'ordre, l'agent de test la reçoit.
func (b *valueWitnessBench) putAndDeploy(t *testing.T, name, value string) *httptest.ResponseRecorder {
	t.Helper()
	return callAPI(b.Server, http.MethodPost, b.path("/actions/deploy"), map[string]any{"variables": map[string]string{name: value}})
}

// deployAndRedeploy fait les deux gestes qui citent la valeur : le premier
// déploiement, qui la pose, puis un redéploiement sans valeur, que le .env de
// la machine suffit à servir.
func (b *valueWitnessBench) deployAndRedeploy(t *testing.T) (responses []string) {
	t.Helper()
	sent := b.putAndDeploy(t, witnessName, witnessValue)
	if sent.Code != http.StatusCreated {
		t.Fatalf("Poser et déployer: %d %s", sent.Code, sent.Body.String())
	}
	b.agent.wait(t)
	redeployed := callAPI(b.Server, http.MethodPost, b.path("/actions/redeploy"), map[string]any{})
	if redeployed.Code != http.StatusCreated {
		t.Fatalf("redeploy: %d %s", redeployed.Code, redeployed.Body.String())
	}
	b.agent.wait(t)
	return []string{sent.Body.String(), redeployed.Body.String()}
}

// requireTheMachineHoldsTheValue : le témoin positif. Sans lui, un banc qui
// ne pose rien « ne trouverait » rien.
func (b *valueWitnessBench) requireTheMachineHoldsTheValue(t *testing.T) {
	t.Helper()
	if got := b.agent.machineEnv()[witnessName]; got != witnessValue {
		t.Fatalf("the .env of the machine holds %q, want the witness: the order did not carry it", got)
	}
}

// places rend tout ce que le serveur et l'agent gardent ou montrent, hors le
// .env de la machine : c'est là, et là seulement, que la valeur vit.
func (b *valueWitnessBench) places(t *testing.T, responses ...string) map[string]string {
	t.Helper()
	places := map[string]string{
		"database dump":  testkit.DumpDatabase(t, b.state.Name()),
		"server journal": b.logs.String(),
		"agent journal":  b.agent.logs.String(),
		"stream":         b.agent.wireText(),
	}
	for index, response := range responses {
		places[fmt.Sprintf("response %d", index+1)] = response
	}
	for _, path := range []string{
		"/api/audit?limit=500", "/api/manifest/export", "/api/actions", "/api/directory/services",
		"/api/directory/services/" + b.serviceID, "/api/directory/services/" + b.serviceID + "/deploy-plan",
		"/api/machines/" + remoteID, "/api/attention",
	} {
		places[path] = callAPI(b.Server, http.MethodGet, path, nil).Body.String()
	}
	err := fs.WalkDir(b.state.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(b.state.FS(), path)
		places["state:"+path] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return places
}

// R-D3-7 (ferme T06-28) : la valeur posée par l'interface n'est que dans le
// .env de la machine. Posée par « Poser et déployer », citée par la sortie de
// Compose, elle n'est ni dans une table (sqlite_master parcouru, action_runs.params
// et verb_requests compris), ni dans l'audit, ni dans le journal du serveur ou de
// l'agent, ni dans l'export, ni dans la sortie du run, ni sur le flux en clair :
// sous aucune des formes que le masque connaît (clair, URL, base64).
func TestR_D3_7_AWitnessValueIsNowhereButTheMachineEnv(t *testing.T) {
	bench := newValueWitnessBench(t)
	responses := bench.deployAndRedeploy(t)
	bench.requireTheMachineHoldsTheValue(t)

	runs := callAPI(bench.Server, http.MethodGet, "/api/actions", nil).Body.String()
	if !strings.Contains(runs, witnessMarker) {
		t.Fatalf("the output of the run does not show the masked citation: the bench cites nothing\n%s", runs)
	}
	for _, found := range findWitness(bench.places(t, responses...), witnessValue) {
		t.Errorf("the witness value is outside the .env of the machine: %s", found)
	}
}

// R-SEC-6 (ferme T06-28) : aucun secret de service dans la base, l'audit ou le
// journal d'un geste. Le banc dit ce qu'il a lu : les lignes que les gestes ont
// écrites y sont (sinon, ne rien trouver ne prouverait rien).
func TestR_SEC_6_NoServiceSecretInBaseAuditOrGestureJournal(t *testing.T) {
	bench := newValueWitnessBench(t)
	bench.deployAndRedeploy(t)
	bench.requireTheMachineHoldsTheValue(t)

	dump := testkit.DumpDatabase(t, bench.state.Name())
	for _, row := range []string{"action_runs: ", "audit_events: ", "docker.deploy", "docker.update", bench.serviceID} {
		if !strings.Contains(dump, row) {
			t.Fatalf("the dump of the database does not hold %q: the gestures wrote nothing it could be searched in", row)
		}
	}
	audit := callAPI(bench.Server, http.MethodGet, "/api/audit?limit=500", nil).Body.String()
	if !strings.Contains(audit, "deploy") {
		t.Fatalf("the audit shows no deployment: %s", audit)
	}
	for place, content := range map[string]string{"database dump": dump, "audit": audit, "journal": bench.logs.String()} {
		for _, found := range findWitness(map[string]string{place: content}, witnessValue) {
			t.Errorf("a service secret is in %s", found)
		}
	}
	// Chaque fichier de l'état, la base brute et son journal compris : ce que
	// sqlite_master ne dit pas.
	for place, content := range bench.places(t) {
		if strings.HasPrefix(place, "state:") {
			for _, found := range findWitness(map[string]string{place: content}, witnessValue) {
				t.Errorf("a service secret is in %s", found)
			}
		}
	}
}

// Une valeur que le serveur refuse (un « ' » ne s'écrit pas dans un .env de
// Compose) n'est répétée ni dans le refus, ni dans l'audit, ni au journal, ni
// dans la base : le refus dit le nom, jamais la valeur. T06-25 : 422 et la clé
// deploy.variable_invalid.
func TestR_D3_7_ARefusedWitnessLeavesNoTrace(t *testing.T) {
	bench := newValueWitnessBench(t)
	const refused = "d3-refus'Kp4/mN8+vB2" // gitleaks:allow
	got := bench.putAndDeploy(t, witnessName, refused)
	if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "deploy.variable_invalid" {
		t.Fatalf("a value with a quote: %d %s, want 422 deploy.variable_invalid", got.Code, got.Body.String())
	}
	if runs := callAPI(bench.Server, http.MethodGet, "/api/actions", nil); strings.Contains(runs.Body.String(), "docker.") {
		t.Fatalf("an order left for a refused value: %s", runs.Body.String())
	}
	places := bench.places(t, got.Body.String())
	for _, found := range findWitness(places, refused) {
		t.Errorf("a refused value left a trace: %s", found)
	}
	if len(bench.agent.machineEnv()) != 0 {
		t.Fatalf("the machine received a value from a refused gesture: %v", bench.agent.machineEnv())
	}
}
