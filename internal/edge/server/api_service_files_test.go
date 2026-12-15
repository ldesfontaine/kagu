package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-34 : l'onglet Fichiers lit les fichiers déclarés et les écrit par
// service.declare (le PUT du service), chacun avec l'empreinte qu'il a lue.

func (b *declareBench) filesPath() string {
	return "/api/directory/services/" + b.blog + "/files"
}

func (b *declareBench) readFiles(t *testing.T) []serviceFileJSON {
	t.Helper()
	got := callAPI(b.Server, http.MethodGet, b.filesPath(), nil)
	if got.Code != http.StatusOK {
		t.Fatalf("files: %d %s", got.Code, got.Body.String())
	}
	var reply serviceFilesResponse
	decodeAPI(t, got, &reply)
	return reply.Files
}

// editFile remplace les fichiers de blog comme l'éditeur : un seul fichier,
// avec l'empreinte lue (read) ; nil, l'éditeur n'a rien lu.
func (b *declareBench) editFile(t *testing.T, name, content string, read *string) *httptest.ResponseRecorder {
	t.Helper()
	file := map[string]any{"name": name, "path": nginxPath, "content": content}
	if read != nil {
		file["read_sha256"] = *read
	}
	body := withUnitKeys(t, b.declaration(t, b.blog), 0, map[string]any{"files": []map[string]any{file}})
	return b.operatorUpdate(t, body)
}

func refusalKeyOf(t *testing.T, got *httptest.ResponseRecorder) string {
	t.Helper()
	var reply apiError
	decodeAPI(t, got, &reply)
	return reply.Error
}

// R-D4-7, D4 §8 : « Deux modifications concurrentes : la seconde reçoit
// directory.file_changed ». Les deux partent de la même empreinte ; la
// première s'écrit, la seconde est refusée et ne touche à rien.
func TestR_D4_7_AStaleEditIsRefusedFileChanged(t *testing.T) {
	b := newDeclareBench(t)
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: "events {}\n"})
	read := b.readFiles(t)
	if len(read) != 1 || read[0].SHA256 != testkit.SHA256Hex([]byte("events {}\n")) {
		t.Fatalf("the list does not carry the digest of the text: %+v", read)
	}

	if first := b.editFile(t, "nginx.conf", "worker_processes 1;\n", &read[0].SHA256); first.Code != http.StatusOK {
		t.Fatalf("first edit: %d %s", first.Code, first.Body.String())
	}
	second := b.editFile(t, "nginx.conf", "worker_processes 9;\n", &read[0].SHA256)
	if second.Code != http.StatusConflict || refusalKeyOf(t, second) != "directory.file_changed" {
		t.Fatalf("second edit: %d %s, want 409 directory.file_changed", second.Code, second.Body.String())
	}
	if files := b.declaredFiles(t); len(files) != 1 || files[0].Content != "worker_processes 1;\n" {
		t.Fatalf("service_files does not carry the first edit: %+v", files)
	}

	// Rouvert, l'éditeur repart de l'empreinte de la première.
	fresh := b.readFiles(t)
	if got := b.editFile(t, "nginx.conf", "worker_processes 9;\n", &fresh[0].SHA256); got.Code != http.StatusOK {
		t.Fatalf("edit after reading again: %d %s", got.Code, got.Body.String())
	}
}

// Deux enregistrements qui arrivent ensemble : un seul passe, l'autre voit
// l'empreinte changée (l'annuaire juge et écrit sous un verrou).
func TestR_D4_7_TwoSimultaneousEditsLetOneThrough(t *testing.T) {
	b := newDeclareBench(t)
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: "events {}\n"})
	read := b.readFiles(t)

	codes := make([]int, 2)
	var wait sync.WaitGroup
	for index := range codes {
		wait.Add(1)
		go func() {
			defer wait.Done()
			codes[index] = b.editFile(t, "nginx.conf", "worker_processes "+string(rune('1'+index))+";\n", &read[0].SHA256).Code
		}()
	}
	wait.Wait()
	if !(codes[0] == http.StatusOK && codes[1] == http.StatusConflict) && !(codes[0] == http.StatusConflict && codes[1] == http.StatusOK) {
		t.Fatalf("codes %v, want one 200 and one 409", codes)
	}
}

// Un fichier que l'éditeur n'a pas lu (nouveau) part d'une empreinte vide :
// si un autre l'a créé entre-temps, la modification est refusée. Sans
// read_sha256, rien n'est jugé (apply, jeton).
func TestR_D4_7_ANewFileStartsFromNothing(t *testing.T) {
	b := newDeclareBench(t)
	if got := b.editFile(t, "nginx.conf", "a\n", new("")); got.Code != http.StatusOK {
		t.Fatalf("new file: %d %s", got.Code, got.Body.String())
	}
	got := b.editFile(t, "nginx.conf", "b\n", new(""))
	if got.Code != http.StatusConflict || refusalKeyOf(t, got) != "directory.file_changed" {
		t.Fatalf("a second creation of the same file: %d %s", got.Code, got.Body.String())
	}
	if got := b.editFile(t, "nginx.conf", "c\n", nil); got.Code != http.StatusOK {
		t.Fatalf("an edit that read nothing is not judged: %d %s", got.Code, got.Body.String())
	}
	if files := b.declaredFiles(t); len(files) != 1 || files[0].Content != "c\n" {
		t.Fatalf("%+v", files)
	}
}

// Une mauvaise empreinte n'écrit rien, et l'empreinte n'est jamais gardée.
func TestR_D4_7_AWrongDigestWritesNothing(t *testing.T) {
	b := newDeclareBench(t)
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: "events {}\n"})
	for _, read := range []string{"", strings.Repeat("0", 64), "not a digest"} {
		got := b.editFile(t, "nginx.conf", "worker_processes 9;\n", &read)
		if got.Code != http.StatusConflict || refusalKeyOf(t, got) != "directory.file_changed" {
			t.Fatalf("read %q: %d %s", read, got.Code, got.Body.String())
		}
	}
	if files := b.declaredFiles(t); len(files) != 1 || files[0].Content != "events {}\n" {
		t.Fatalf("a refused edit wrote: %+v", files)
	}
	if strings.Contains(callAPI(b.Server, http.MethodGet, "/api/manifest/export", nil).Body.String(), "read_sha256") {
		t.Fatal("the digest read is kept in the export")
	}
}

// Les routes de lecture : la liste, un fichier (le nom échappé s'il porte un
// « / »), 404 pour un inconnu ; un fichier qui cite un secret se lit avec sa
// référence, jamais rempli.
func TestServiceFiles_ListAndGetOne(t *testing.T) {
	b := newDeclareBench(t)
	b.seedSecret(t)
	b.seedConfDir(t, "/etc/app", directory.FileDefinition{Name: "routes/a.yml", Content: nginxContent})

	files := b.readFiles(t)
	if len(files) != 1 {
		t.Fatalf("%+v", files)
	}
	file := files[0]
	if file.Unit != "app" || file.Name != "routes/a.yml" || file.Path != "" || file.Mount != "/etc/app/routes/a.yml" ||
		file.Content != nginxContent || len(file.Refs) != 1 || file.Refs[0] != "DB_PASSWORD" || !file.Pending {
		t.Fatalf("%+v", file)
	}

	one := callAPI(b.Server, http.MethodGet, b.filesPath()+"/app/"+"routes/a.yml", nil)
	if one.Code != http.StatusOK {
		t.Fatalf("one file: %d %s", one.Code, one.Body.String())
	}
	var read serviceFileJSON
	decodeAPI(t, one, &read)
	if read.SHA256 != file.SHA256 || read.Content != nginxContent {
		t.Fatalf("%+v", read)
	}
	if missing := callAPI(b.Server, http.MethodGet, b.filesPath()+"/app/absent.conf", nil); missing.Code != http.StatusNotFound {
		t.Fatalf("an unknown file: %d", missing.Code)
	}
	if missing := callAPI(b.Server, http.MethodGet, "/api/directory/services/svc_none/files", nil); missing.Code != http.StatusNotFound {
		t.Fatalf("an unknown service: %d", missing.Code)
	}
}

// R-GESTE-7 : un jeton lit les fichiers (niveau 0), jamais leur texte tant
// qu'il n'a pas sa forme marquée (T11-02) ; la personne, elle, le lit.
func TestServiceFiles_ATokenReadsTheFilesNeverTheText(t *testing.T) {
	b := newDeclareBench(t)
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: "events {}\n"})
	// Témoin : la session lit le texte ; sans lui, le test ne prouve rien.
	if files := b.readFiles(t); len(files) != 1 || files[0].Content != "events {}\n" {
		t.Fatalf("the operator does not read the text: %+v", files)
	}
	for _, path := range []string{b.filesPath(), b.filesPath() + "/app/nginx.conf"} {
		got := callBearerWith(b.Server, http.MethodGet, path, b.bearer, "")
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "nginx.conf") ||
			strings.Contains(got.Body.String(), "events") {
			t.Errorf("%s: %d %s, want 200 with the name, without the text", path, got.Code, got.Body.String())
		}
	}
	b.checkOrdersKeepTheTextFromAToken(t)
	b.checkExportKeepsTheTextFromAToken(t)
}

// L'export de l'annuaire écrit le contenu des fichiers déclarés : à la
// personne tel quel, à un jeton avec le nom et le chemin, sans le texte.
func (b *declareBench) checkExportKeepsTheTextFromAToken(t *testing.T) {
	t.Helper()
	const fileWitness = "witness-file-text"
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: fileWitness + "\n"})
	// Témoin : la session lit le texte dans l'export ; sans lui, le test ne prouve rien.
	operator := callAPI(b.Server, http.MethodGet, "/api/manifest/export", nil)
	if operator.Code != http.StatusOK || !strings.Contains(operator.Body.String(), fileWitness) {
		t.Fatalf("the operator does not read the text in the export: %d %s", operator.Code, operator.Body.String())
	}
	got := callBearerWith(b.Server, http.MethodGet, "/api/manifest/export", b.bearer, "")
	body := got.Body.String()
	if got.Code != http.StatusOK || !strings.Contains(body, "nginx.conf") || !strings.Contains(body, nginxPath) {
		t.Fatalf("/api/manifest/export: %d %s, want 200 with the file name and path", got.Code, body)
	}
	if strings.Contains(body, fileWitness) || strings.Contains(body, "content:") {
		t.Errorf("/api/manifest/export gives a token the text: %s", body)
	}
}

// Les ordres de déploiement portent le compose et le contenu des fichiers :
// la liste des ordres les rend à la personne, à un jeton sans eux, avec les
// noms et les empreintes.
func (b *declareBench) checkOrdersKeepTheTextFromAToken(t *testing.T) {
	t.Helper()
	const composeWitness, fileWitness = "witness-compose-text", "witness-file-text"
	params, err := json.Marshal(agentwire.DockerParams{
		ServiceID: b.blog, Project: "blog", Folder: "blog", Compose: "services:\n  app: # " + composeWitness + "\n",
		Files: []agentwire.OrderFile{{Unit: "app", Name: "nginx.conf", SHA256: "abc123", Content: []byte(fileWitness), Refs: []string{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := b.machines.Get(context.Background(), remoteID)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	run := action.Run{
		ID: "run_witness", Kind: agentwire.KindDockerDeploy, Params: params, MachineID: remoteID, MachineName: found.Name, AgentID: found.Agent.ID,
		State: action.StateSent, NotAfter: at.Add(action.OrderLifetime), RequestedAt: at,
		RequestedBy: "operator:" + testSessionID, RequestedByLabel: testUsername,
	}
	if _, err := b.db.InsertRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	witnesses := []string{composeWitness, fileWitness, base64.StdEncoding.EncodeToString([]byte(fileWitness))}
	// Témoin : la session lit les ordres tels qu'ils sont ; sans lui, le test ne prouve rien.
	operator := callAPI(b.Server, http.MethodGet, "/api/actions", nil).Body.String()
	if !strings.Contains(operator, composeWitness) || !strings.Contains(operator, base64.StdEncoding.EncodeToString([]byte(fileWitness))) {
		t.Fatalf("the operator does not read the order: %s", operator)
	}
	// La liste et le run lu seul (GET /api/actions/{id}) rendent l'ordre par
	// le même chemin ; les deux le prouvent.
	for _, path := range []string{"/api/actions", "/api/actions/run_witness"} {
		got := callBearerWith(b.Server, http.MethodGet, path, b.bearer, "")
		body := got.Body.String()
		if got.Code != http.StatusOK || !strings.Contains(body, "run_witness") || !strings.Contains(body, "nginx.conf") || !strings.Contains(body, "abc123") {
			t.Fatalf("%s: %d %s, want 200 with the order, the file name and its sha256", path, got.Code, body)
		}
		for _, witness := range witnesses {
			if strings.Contains(body, witness) {
				t.Errorf("%s gives a token %q: %s", path, witness, body)
			}
		}
	}
}

// Des paramètres qui ne se lisent pas ne sortent pas à un jeton.
func TestWithoutOrderText_UnreadableParamsAreDropped(t *testing.T) {
	for _, params := range []string{"", "[1]", "not json"} {
		if got := string(withoutOrderText(json.RawMessage(params))); got != "{}" {
			t.Errorf("%q gives %s, want {}", params, got)
		}
	}
	if got := string(withoutOrderText(json.RawMessage(`{"files":"x","project":"p"}`))); got != `{"project":"p"}` {
		t.Errorf("files that are not a list stay: %s", got)
	}
}

// R-D4-4, D4 §5 : l'éditeur change la déclaration, jamais la machine. Un
// fichier enregistré n'envoie aucun ordre ; il attend (pending) ; le
// déploiement seul le porte à l'agent.
func TestR_D4_4_TheEditorChangesTheDeclarationNeverTheMachine(t *testing.T) {
	server := newTestServer(t)
	id, _ := deploySetupSession(t, server, "observe,docker.deploy,docker.update")
	base := "/api/directory/services/" + id
	runs := func() int {
		var reply actionsResponse
		decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/actions", nil), &reply)
		return len(reply.Runs)
	}
	before := runs()

	read, err := server.db.GetDeclaredService(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	file := map[string]any{"name": "nginx.conf", "path": nginxPath, "content": "events {}\n", "read_sha256": ""}
	body := withUnitKeys(t, read.Definition(), 0, map[string]any{"files": []map[string]any{file}})
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	if got := callAPI(server.Server, http.MethodPut, base, payload); got.Code != http.StatusOK {
		t.Fatalf("save: %d %s", got.Code, got.Body.String())
	}
	if after := runs(); after != before {
		t.Fatalf("saving a file sent an order: %d runs, %d before", after, before)
	}
	listed := callAPI(server.Server, http.MethodGet, base+"/files", nil)
	var files serviceFilesResponse
	decodeAPI(t, listed, &files)
	if len(files.Files) != 1 || !files.Files[0].Pending || files.Files[0].Content != "events {}\n" {
		t.Fatalf("the saved file does not wait for the next deployment: %s", listed.Body.String())
	}

	if sent := callAPI(server.Server, http.MethodPost, base+"/actions/deploy", map[string]any{}); sent.Code != http.StatusCreated {
		t.Fatalf("deploy: %d %s", sent.Code, sent.Body.String())
	}
	if after := runs(); after != before+1 {
		t.Fatalf("deploying sent %d orders, want 1", after-before)
	}
}

// Liste fermée : chaque clé d'un ordre de déploiement est jugée, gardée ou
// retirée à un jeton. Une clé ajoutée à DockerParams sans être nommée ici
// fait rougir ce test : on décide alors si elle porte un texte venu d'ailleurs.
func TestWithoutOrderText_EveryDockerParamsFieldIsJudged(t *testing.T) {
	removed := []string{"compose"}
	kept := map[string]string{
		"service_id": `"x"`, "project": `"x"`, "folder": `"x"`, "data_dirs": `[]`,
		// Le contenu de chaque fichier part, le fichier reste (nom, empreinte).
		"files":      `[]`,
		"env_change": `{}`, "prepare": `true`, "rollback": `{}`, "pre_deploy": `[]`,
		"migrates_on_start": `[]`, "first_start": `{}`, "addresses": `[]`, "route": `"x"`,
		"passwords_sent": `true`, "proxy_subnet": `"x"`,
	}
	judged := func(key string) bool { _, kept := kept[key]; return kept || slices.Contains(removed, key) }
	paramsType := reflect.TypeFor[agentwire.DockerParams]()
	for index := range paramsType.NumField() {
		key, _, _ := strings.Cut(paramsType.Field(index).Tag.Get("json"), ",")
		if !judged(key) {
			t.Errorf("DockerParams.%s: neither kept nor removed for a token", key)
			continue
		}
		stripped := string(withoutOrderText(json.RawMessage(`{"` + key + `":` + kept[key] + `}`)))
		if slices.Contains(removed, key) && strings.Contains(stripped, `"`+key+`"`) {
			t.Errorf("DockerParams.%s must be removed for a token: %s", key, stripped)
		}
		if _, isKept := kept[key]; isKept && !strings.Contains(stripped, `"`+key+`"`) {
			t.Errorf("DockerParams.%s must be kept for a token: %s", key, stripped)
		}
	}
	for key := range kept {
		if !slices.ContainsFunc(reflect.VisibleFields(paramsType), func(field reflect.StructField) bool {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			return name == key
		}) {
			t.Errorf("%q is judged but is not a DockerParams field", key)
		}
	}
}
