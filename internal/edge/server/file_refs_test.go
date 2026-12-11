package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-33 (PREP-T06-33.md) : un fichier déclaré cite un secret par
// {{kagu:NOM}} ; seul l'agent le remplit, sur la machine (le remplissage se
// teste dans internal/edge/agent). Côté serveur : la valeur témoin, posée au
// déploiement, n'est dans aucune table, ni dans le run, ni dans l'export, ni
// dans le journal du serveur ; l'ordre et l'export portent le fichier
// déclaré, référence comprise.

// La valeur témoin de l'essai E06-40 (14-essais.md), propre à ce test.
const fileRefWitness = "TEMOIN-7f3a9c2e51-d4r5" // gitleaks:allow

const fileRefContent = "account default\npassword = {{kagu:SMTP_PASSWORD}}\n# proxy_set_header Host $host;\n"

// declareSecretOf déclare, sur le service de ce nom, la variable secrète
// saisie name, sans valeur (un fichier ne cite qu'un nom déclaré, R-D4-5).
func (ts *testServer) declareSecretOf(t *testing.T, serviceName, name string) {
	t.Helper()
	ctx := context.Background()
	services, err := ts.db.ListDeclaredServices(ctx, directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range services {
		if service.Name != serviceName {
			continue
		}
		definition := service.Definition()
		definition.Variables = append(definition.Variables, directory.Variable{
			Name: name, Birth: directory.BirthTyped, Aliases: []string{}, Source: directory.SourceOperator,
		})
		if _, err := ts.directory.UpdateService(ctx, service.ID, definition); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("no service %s", serviceName)
}

// declareCitation déclare la variable secrète saisie name, sans valeur, et un
// fichier de la première unité qui la cite : par l'annuaire, comme apply.
func (ts *testServer) declareCitation(t *testing.T, serviceID, name, file, path, content string) {
	t.Helper()
	ctx := context.Background()
	read, err := ts.db.GetDeclaredService(ctx, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	definition := read.Definition()
	definition.Variables = append(definition.Variables, directory.Variable{
		Name: name, Birth: directory.BirthTyped, Aliases: []string{}, Source: directory.SourceOperator,
	})
	definition.Units[0].Files = append(definition.Units[0].Files, directory.FileDefinition{Name: file, Path: path, Content: content})
	if _, err := ts.directory.UpdateService(ctx, serviceID, definition); err != nil {
		t.Fatal(err)
	}
}

// R-D4-5, D4 §8 : « Un fichier qui cite {{kagu:SMTP_PASSWORD}} est écrit
// rempli sur la machine ; la valeur témoin n'est ni en base, ni dans le run,
// ni dans l'export ». Le test qui ferme le ticket.
func TestR_D4_5_AReferenceIsFilledOnTheMachineOnly(t *testing.T) {
	server := newTestServer(t)
	ctx := context.Background()
	id, session := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + id
	server.declareCitation(t, id, "SMTP_PASSWORD", "msmtprc", "/etc/msmtprc", fileRefContent)

	sent := callAPI(server.Server, http.MethodPost, base+"/actions/deploy", map[string]any{"variables": map[string]string{"SMTP_PASSWORD": fileRefWitness}})
	if sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	var run actionRunJSON
	decodeAPI(t, sent, &run)

	// L'ordre porte le fichier déclaré, jamais rempli.
	stored, err := server.db.GetActionRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(stored.Params, &params); err != nil {
		t.Fatal(err)
	}
	if len(params.Files) != 1 || string(params.Files[0].Content) != fileRefContent {
		t.Fatalf("the order does not carry the declared file: %+v", params.Files)
	}

	// L'agent rapporte l'empreinte du contenu déclaré.
	result := agentwire.ActionResult{RunID: run.ID, State: agentwire.ActionSucceeded, Deploy: &agentwire.DeployReport{
		Files: map[string]string{"app/msmtprc": testkit.SHA256Hex([]byte(fileRefContent))},
	}}
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{result}}
	if got := server.agentPost(session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("report: %d %s", got.Code, got.Body.String())
	}

	exported := callAPI(server.Server, http.MethodGet, "/api/manifest/export", nil)
	if exported.Code != http.StatusOK {
		t.Fatalf("export: %d %s", exported.Code, exported.Body.String())
	}
	if !strings.Contains(exported.Body.String(), "{{kagu:SMTP_PASSWORD}}") {
		t.Fatalf("the export does not carry the declared file:\n%s", exported.Body.String())
	}
	reads := map[string]string{
		"export":  exported.Body.String(),
		"runs":    callAPI(server.Server, http.MethodGet, "/api/actions", nil).Body.String(),
		"plan":    callAPI(server.Server, http.MethodGet, base+"/deploy-plan", nil).Body.String(),
		"service": callAPI(server.Server, http.MethodGet, base, nil).Body.String(),
		"files":   callAPI(server.Server, http.MethodGet, base+"/files", nil).Body.String(),
		"audit":   callAPI(server.Server, http.MethodGet, "/api/audit", nil).Body.String(),
		"logs":    server.logs.String(),
	}
	for _, form := range []string{
		fileRefWitness,
		base64.StdEncoding.EncodeToString([]byte(fileRefWitness)),
		url.QueryEscape(fileRefWitness),
		testkit.SHA256Hex([]byte(strings.Replace(fileRefContent, "{{kagu:SMTP_PASSWORD}}", fileRefWitness, 1))),
	} {
		if columns := server.witnessColumns(t, form); len(columns) != 0 {
			t.Errorf("%q is stored in %v", form, columns)
		}
		for name, body := range reads {
			if strings.Contains(body, form) {
				t.Errorf("%q is in the %s", form, name)
			}
		}
	}
}

// witnessColumns rend chaque table et colonne de la base dont une ligne
// contient needle, lue à part, en lecture seule.
func (ts *testServer) witnessColumns(t *testing.T, needle string) []string {
	t.Helper()
	path := filepath.Join(ts.state.Name(), brand.DatabaseFile)
	reader, err := sql.Open("sqlite", "file:"+path+"?"+url.Values{"mode": {"ro"}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tables := queryNames(t, reader, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	var found []string
	for _, table := range tables {
		for _, column := range queryNames(t, reader, `SELECT name FROM pragma_table_info(?)`, table) {
			var count int
			query := fmt.Sprintf(`SELECT count(*) FROM %q WHERE instr(CAST(%q AS TEXT), ?) > 0`, table, column)
			if err := reader.QueryRow(query, needle).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count > 0 {
				found = append(found, table+"."+column)
			}
		}
	}
	return found
}

func queryNames(t *testing.T, reader *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := reader.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}
