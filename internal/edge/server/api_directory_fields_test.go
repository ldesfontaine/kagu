package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-36 (ARB-48) : env, expose, depends_on et health entrent par l'API
// (unitRequest) et en sortent (unitJSON), sous les clés de D1 §5. Les corps
// de ces tests sont écrits en JSON brut : ils fixent les clés du contrat,
// pas les noms de champs Go.

// definitionText écrit la déclaration entière, les quatre champs compris :
// bodyOf passe par unitRequest, qui peut ne pas les porter.
func definitionText(t *testing.T, definition any) string {
	t.Helper()
	encoded, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// withUnitKeys rend le corps de la déclaration, avec les clés données posées
// sur l'unité d'indice index.
func withUnitKeys(t *testing.T, definition directory.ServiceDefinition, index int, keys map[string]any) string {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(bodyOf(t, definition)), &body); err != nil {
		t.Fatal(err)
	}
	units, _ := body["units"].([]any)
	unit, _ := units[index].(map[string]any)
	for key, value := range keys {
		unit[key] = value
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// operatorUpdate remplace blog comme l'écran : la session du banc, le corps
// en JSON.
func (b *declareBench) operatorUpdate(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	return callAPI(b.Server, http.MethodPut, "/api/directory/services/"+b.blog, payload)
}

// healthKeys : un contrôle de santé, tel que le fichier d'apply et l'API
// l'écrivent (D1 §5 : les noms de Compose, des secondes entières).
func healthKeys(test ...string) map[string]any {
	return map[string]any{"test": test, "interval": 30, "timeout": 5, "retries": 3, "start_period": 10}
}

// withDatabase déclare « db » à côté de « app » dans blog, sans champ
// nouveau : le décor de depends_on.
func (b *declareBench) withDatabase(t *testing.T) directory.ServiceDefinition {
	t.Helper()
	definition := b.blogDeclare
	definition.Units = append(slices.Clone(definition.Units), directory.UnitDefinition{Name: "db", Image: "postgres", Version: "16.4"})
	if _, err := b.directory.UpdateService(context.Background(), b.blog, definition); err != nil {
		t.Fatal(err)
	}
	return b.declaration(t, b.blog)
}

// R-D1-15 : ces quatre champs changent ce que le service exécute ; par
// jeton, les ajouter est une demande (202), l'annuaire ne bouge pas. Le
// ticket ferme sur health.test ; les trois autres suivent la même porte
// tant que T06-15 n'a pas posé le niveau 1 des noms de variables.
func TestR_D1_15_ATokenThatAddsAFieldGetsARequest(t *testing.T) {
	b := newDeclareBench(t)
	base := b.withDatabase(t)
	cases := []struct {
		name  string
		unit  int
		keys  map[string]any
		field string
	}{
		{"health.test", 1, map[string]any{"health": healthKeys("pg_isready", "-U", "postgres")}, "units[db].health"},
		{"env", 0, map[string]any{"env": map[string]any{"url": "https://blog.example.org"}}, "units[app].env"},
		{"expose", 0, map[string]any{"expose": []string{"9000"}}, "units[app].expose"},
		{"depends_on", 0, map[string]any{"depends_on": []string{"db"}}, "units[app].depends_on"},
		{"data_mounts", 0, map[string]any{"data_mounts": []map[string]string{{"name": "data", "path": "/var/www/html"}}}, "units[app].data_mounts"},
		{"command", 0, map[string]any{"command": []string{"node", "server.js"}}, "units[app].command"},
		{"entrypoint", 0, map[string]any{"entrypoint": []string{"/sbin/tini", "--"}}, "units[app].entrypoint"},
		{"memory_limit_mb", 0, map[string]any{"memory_limit_mb": 512}, "units[app].memory_limit_mb"},
	}
	for _, c := range cases {
		reply := requireRequest(t, c.name, b.update(b.bearer, b.blog, withUnitKeys(t, base, c.unit, c.keys)))
		if now := b.declaration(t, b.blog); definitionText(t, now) != definitionText(t, base) {
			t.Fatalf("%s: the directory changed: %+v", c.name, now)
		}
		var filed *verbRequestJSON
		for _, request := range b.pendingRequests(t) {
			if request.ID == reply.RequestID {
				filed = &request
			}
		}
		if filed == nil || filed.Declaration == nil || !slices.ContainsFunc(filed.Declaration.Redefines, func(field declarationFieldJSON) bool { return field.Field == c.field }) {
			t.Errorf("%s: the request does not name %s: %+v", c.name, c.field, filed)
		}
	}
}

// Confirmée, la demande qui ajoute health.test s'écrit : l'annuaire porte
// le contrôle, l'agent IA ne l'a pas écrit lui-même.
func TestR_D1_15_AConfirmedHealthTestIsWritten(t *testing.T) {
	b := newDeclareBench(t)
	base := b.withDatabase(t)
	reply := requireRequest(t, "health.test", b.update(b.bearer, b.blog,
		withUnitKeys(t, base, 1, map[string]any{"health": healthKeys("pg_isready", "-U", "postgres")})))
	if got := b.confirmRequest(reply.RequestID); got.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	health := b.declaration(t, b.blog).Units[1].Health
	want := agentwire.ComposeHealth{Test: []string{"pg_isready", "-U", "postgres"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3, StartPeriodSeconds: 10}
	if health == nil || !slices.Equal(health.Test, want.Test) || health.IntervalSeconds != 30 || health.TimeoutSeconds != 5 || health.Retries != 3 || health.StartPeriodSeconds != 10 {
		t.Fatalf("health %+v, want %+v", health, want)
	}
}

// L'opérateur déclare sans demande : les quatre clés s'écrivent, la fiche les
// rend sous les mêmes clés, et le corps qu'un formulaire renverrait tel quel
// ne change rien (sinon enregistrer la fiche effacerait les champs).
func TestR_C1_9_TheOperatorWritesAndReadsTheFourKeysAndAFormRoundTripKeepsThem(t *testing.T) {
	b := newDeclareBench(t)
	base := b.withDatabase(t)
	body := withUnitKeys(t, base, 0, map[string]any{
		"env": map[string]any{"url": "https://blog.example.org", "APP_URL": "https://${address}/"}, "expose": []string{"9000", "9001/udp"}, "depends_on": []string{"db"},
	})
	if got := b.operatorUpdate(t, body); got.Code != http.StatusOK {
		t.Fatalf("operator: %d %s", got.Code, got.Body.String())
	}
	withHealth := withUnitKeys(t, b.declaration(t, b.blog), 1, map[string]any{"health": healthKeys("pg_isready")})
	if got := b.operatorUpdate(t, withHealth); got.Code != http.StatusOK {
		t.Fatalf("operator health: %d %s", got.Code, got.Body.String())
	}

	now := b.declaration(t, b.blog)
	app, db := now.Units[0], now.Units[1]
	if app.Env["url"] != "https://blog.example.org" || app.Env["APP_URL"] != "https://${address}/" || !slices.Equal(app.Expose, []string{"9000", "9001/udp"}) ||
		!slices.Equal(app.DependsOn, []string{"db"}) || db.Health == nil || !slices.Equal(db.Health.Test, []string{"pg_isready"}) {
		t.Fatalf("the directory does not hold the four fields: %+v %+v", app, db)
	}

	// La fiche les rend sous les clés de D1 §5.
	var detail struct {
		Units []map[string]json.RawMessage `json:"units"`
	}
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.blog, nil), &detail)
	for index, keys := range [][]string{{"env", "expose", "depends_on", "health"}, {"env", "expose", "depends_on", "health"}} {
		for _, key := range keys {
			if _, found := detail.Units[index][key]; !found {
				t.Errorf("unit %d: the sheet has no %q", index, key)
			}
		}
	}
	var health map[string]any
	if err := json.Unmarshal(detail.Units[1]["health"], &health); err != nil || len(health) != 5 {
		t.Fatalf("health %s: %v, want test, interval, timeout, retries, start_period", detail.Units[1]["health"], err)
	}

	// Le corps du formulaire : la fiche renvoyée, moins ce qui n'est que lu.
	var returned map[string]any
	units := make([]any, 0, len(detail.Units))
	for _, unit := range detail.Units {
		keep := map[string]any{}
		for key, raw := range unit {
			if key == "kind" || key == "observed" {
				continue
			}
			var value any
			_ = json.Unmarshal(raw, &value)
			keep[key] = value
		}
		units = append(units, keep)
	}
	returned = map[string]any{"machine_id": now.MachineID, "name": now.Name, "title": now.Title, "nature": string(now.Nature), "category": string(now.Category),
		"origin": string(now.Origin), "compose_project": now.ComposeProject, "provides": []string{}, "units": units, "environment_id": now.EnvironmentID}
	if got := callAPI(b.Server, http.MethodPut, "/api/directory/services/"+b.blog, returned); got.Code != http.StatusOK {
		t.Fatalf("the sheet sent back: %d %s", got.Code, got.Body.String())
	}
	if again := b.declaration(t, b.blog); definitionText(t, again) != definitionText(t, now) {
		t.Fatalf("the sheet sent back changed the declaration:\n%s\n%s", definitionText(t, again), definitionText(t, now))
	}
}

// Le jeton qui renvoie un corps sans les quatre clés n'a pas le droit de les
// effacer sans demande : l'absence d'un champ qui existe est une
// redéfinition (202), pas un oubli sans suite.
func TestR_D1_15_ATokenThatOmitsTheFieldsCannotEraseThemWithoutARequest(t *testing.T) {
	b := newDeclareBench(t)
	base := b.withDatabase(t)
	seeded := base
	seeded.Units = slices.Clone(base.Units)
	seeded.Units[0].Env = map[string]string{"url": "https://blog.example.org"}
	seeded.Units[0].DependsOn = []string{"db"}
	seeded.Units[1].Health = &agentwire.ComposeHealth{Test: []string{"pg_isready"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3}
	if _, err := b.directory.UpdateService(context.Background(), b.blog, seeded); err != nil {
		t.Fatal(err)
	}
	held := b.declaration(t, b.blog)

	var omitted map[string]any
	if err := json.Unmarshal([]byte(bodyOf(t, held)), &omitted); err != nil {
		t.Fatal(err)
	}
	for _, unit := range omitted["units"].([]any) {
		for _, key := range []string{"env", "expose", "depends_on", "health"} {
			delete(unit.(map[string]any), key)
		}
	}
	encoded, _ := json.Marshal(omitted)
	requireRequest(t, "omitted keys", b.update(b.bearer, b.blog, string(encoded)))
	if now := b.declaration(t, b.blog); definitionText(t, now) != definitionText(t, held) {
		t.Fatalf("a token erased fields without a confirmation: %+v", now.Units)
	}

	// Renvoyer ce qui est déclaré, avec une version de plus, reste le
	// niveau 1 : les champs sont gardés, aucune demande.
	same := withUnitKeys(t, held, 0, map[string]any{"version": "5.81"})
	if got := b.update(b.bearer, b.blog, same); got.Code != http.StatusOK {
		t.Fatalf("same fields and a new version: %d %s, want 200", got.Code, got.Body.String())
	}
	if now := b.declaration(t, b.blog); now.Units[0].Version != "5.81" || now.Units[0].Env["url"] != "https://blog.example.org" || now.Units[1].Health == nil {
		t.Fatalf("the version moved but the fields did not stay: %+v", now.Units)
	}
}

// Une valeur refusée l'est avant d'être une demande : un jeton ne dépose pas
// une demande que l'opérateur ne pourrait pas confirmer. Chaque cas a sa clé
// (R-D1-3 : CMD-SHELL, tout $ hors des deux marqueurs, cycle).
func TestR_D1_3_AnInvalidFieldIsRefusedBeforeItBecomesARequest(t *testing.T) {
	b := newDeclareBench(t)
	base := b.withDatabase(t)
	cycle := func() string {
		var body map[string]any
		_ = json.Unmarshal([]byte(withUnitKeys(t, base, 0, map[string]any{"depends_on": []string{"db"}})), &body)
		body["units"].([]any)[1].(map[string]any)["depends_on"] = []string{"app"}
		encoded, _ := json.Marshal(body)
		return string(encoded)
	}()
	cases := []struct {
		name string
		body string
		key  string
	}{
		{"CMD-SHELL", withUnitKeys(t, base, 1, map[string]any{"health": healthKeys("CMD-SHELL", "pg_isready || exit 1")}), "directory.health_invalid"},
		{"health hors borne", withUnitKeys(t, base, 1, map[string]any{"health": map[string]any{"test": []string{"pg_isready"}, "interval": 1, "timeout": 5, "retries": 3, "start_period": 0}}), "directory.health_invalid"},
		{"$ d'une autre variable", withUnitKeys(t, base, 0, map[string]any{"env": map[string]any{"PASSWORD": "${DB_PASSWORD}"}}), "directory.env_invalid"},
		{"port avec hôte", withUnitKeys(t, base, 0, map[string]any{"expose": []string{"8080:80"}}), "directory.expose_invalid"},
		{"dépendance sur soi", withUnitKeys(t, base, 0, map[string]any{"depends_on": []string{"app"}}), "directory.depends_on_invalid"},
		{"cycle app → db → app", cycle, "directory.depends_on_invalid"},
	}
	for _, c := range cases {
		for who, got := range map[string]*httptest.ResponseRecorder{
			"token":    b.update(b.bearer, b.blog, c.body),
			"operator": b.operatorUpdate(t, c.body),
		} {
			if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != c.key {
				t.Errorf("%s by %s: %d %s, want 422 %s", c.name, who, got.Code, got.Body.String(), c.key)
			}
		}
	}
	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Fatalf("requests filed: %+v", pending)
	}
}

// R-D1-4 (ARB-52) : une unité à deux dossiers, éditée par l'API, garde ses
// deux dossiers, leurs dir, et la commande, l'entrypoint et la limite de
// mémoire : une édition n'efface aucun champ de l'unité. Le dir d'une requête
// n'est jamais pris : l'annuaire l'a figé.
func TestR_D1_4_AnEditByTheAPIKeepsEveryFolder(t *testing.T) {
	b := newDeclareBench(t)
	body := withUnitKeys(t, b.blogDeclare, 0, map[string]any{
		"data_mounts":     []map[string]string{{"name": "data", "path": "/var/www/html"}, {"name": "uploads", "path": "/srv/uploads"}},
		"command":         []string{"node", "server.js"},
		"entrypoint":      []string{"/sbin/tini", "--"},
		"memory_limit_mb": 512,
	})
	if got := b.operatorUpdate(t, body); got.Code != http.StatusOK {
		t.Fatalf("operator: %d %s", got.Code, got.Body.String())
	}
	declared := b.declaration(t, b.blog)
	app := declared.Units[0]
	if directory.DataMountsSummary(app.DataMounts) != "data:/var/www/html, uploads:/srv/uploads" || app.DataMounts[0].Dir == "" || app.DataMounts[1].Dir == "" ||
		!slices.Equal(app.Command, []string{"node", "server.js"}) || !slices.Equal(app.Entrypoint, []string{"/sbin/tini", "--"}) || app.MemoryLimitMB != 512 {
		t.Fatalf("the directory does not hold the folders and the command: %+v", app)
	}

	// La fiche rend les deux dossiers avec leur dir, et la commande.
	var detail struct {
		Units []unitJSON `json:"units"`
	}
	decodeAPI(t, callAPI(b.Server, http.MethodGet, "/api/directory/services/"+b.blog, nil), &detail)
	if got := detail.Units[0]; len(got.DataMounts) != 2 || got.DataMounts[1].Dir != app.DataMounts[1].Dir || got.MemoryLimitMB != 512 || !slices.Equal(got.Command, app.Command) {
		t.Fatalf("the sheet: %+v", got)
	}

	// Une édition qui ne touche pas à l'unité (le titre) : le corps de la
	// fiche, renvoyé tel quel, ne change rien, dir compris.
	retitled := declared
	retitled.Title = "Blog of the house"
	if got := b.operatorUpdate(t, bodyOf(t, retitled)); got.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", got.Code, got.Body.String())
	}
	if after := b.declaration(t, b.blog); definitionText(t, after.Units[0]) != definitionText(t, declared.Units[0]) {
		t.Fatalf("an edit that did not touch the unit changed it:\n%+v\n%+v", after.Units[0], declared.Units[0])
	}

	// Un dir dans la requête n'est jamais pris.
	hostile := withUnitKeys(t, declared, 0, map[string]any{"data_mounts": []map[string]string{
		{"name": "data", "path": "/var/www/html", "dir": "elsewhere"}, {"name": "uploads", "path": "/srv/uploads", "dir": "../x"},
	}})
	if got := b.operatorUpdate(t, hostile); got.Code != http.StatusOK {
		t.Fatalf("hostile dir: %d %s", got.Code, got.Body.String())
	}
	for index, mount := range b.declaration(t, b.blog).Units[0].DataMounts {
		if mount.Dir != app.DataMounts[index].Dir {
			t.Errorf("mount %s took the dir %q from a request, kept %q", mount.Name, mount.Dir, app.DataMounts[index].Dir)
		}
	}
}

// Le premier dossier qu'un corps envoie sans nom prend celui de
// directory.DataPathMount : l'écran ne le choisit pas.
func TestR_D1_4_AFirstFolderWithoutANameGetsTheDefaultName(t *testing.T) {
	b := newDeclareBench(t)
	body := withUnitKeys(t, b.blogDeclare, 0, map[string]any{"data_mounts": []map[string]string{{"name": "", "path": "/var/www/html"}}})
	if got := b.operatorUpdate(t, body); got.Code != http.StatusOK {
		t.Fatalf("operator: %d %s", got.Code, got.Body.String())
	}
	if mounts := b.declaration(t, b.blog).Units[0].DataMounts; len(mounts) != 1 || mounts[0].Name != directory.DataPathMount {
		t.Fatalf("folders %+v", mounts)
	}
}
