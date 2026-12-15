package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Les ponts et les formes de l'assistant (T08-04) : un modèle d'essai se range
// dans catalog_models comme T08-02 le fait, et les formes sont celles des
// routes.

const assistantInstallPath = "/api/catalog/install"

// assistantModel est une ligne de catalog_models : l'en-tête et le bloc
// service d'un model.yml. Les noms d'applications sont des lignes de test, jamais du code
// de production (R-D6-10).
type assistantModel struct {
	Name    string
	Version int
	// Source : « import » pour une version importée ; vide, un modèle officiel.
	Source   string
	Digest   string
	Title    string
	Category string
	Nature   string
	// Fragment : le bloc service du modèle.
	Fragment string
	Icon     []byte
	IconType string
	// FirstAccount : « open » (R-D6-14 b), vide : l'application naît installée.
	FirstAccount string
	// File : le model.yml tel qu'il est au dépôt, pour un modèle officiel ;
	// il remplace l'en-tête et le fragment d'essai.
	File string
}

// modelFile est le model.yml de la ligne.
func (model assistantModel) modelFile() string {
	if model.File != "" {
		return model.File
	}
	header := fmt.Sprintf("model: 1\nname: %s\nversion: %d\ntitle: %s\nsummary: Un modèle d'essai.\ncategory: %s\nnature: %s\n",
		model.Name, model.Version, model.Title, model.Category, model.Nature)
	if model.FirstAccount != "" {
		header += "first_account: " + model.FirstAccount + "\n"
	}
	return header + model.Fragment
}

// seedAssistantModel range le modèle dans catalog_models et rend la ligne
// telle qu'elle est : l'empreinte est celle du fichier.
func (ts *testServer) seedAssistantModel(t *testing.T, model assistantModel) assistantModel {
	t.Helper()
	model.Digest = shape.DigestOf([]byte(model.modelFile()))
	ts.writeAssistantModel(t, model)
	return model
}

// replaceAssistantModel range une nouvelle version sous le même nom : l'import
// qui a changé le modèle pendant qu'un assistant était ouvert (D6 §6).
func (ts *testServer) replaceAssistantModel(t *testing.T, model assistantModel) {
	t.Helper()
	model.Digest = shape.DigestOf([]byte(model.modelFile()))
	ts.writeAssistantModel(t, model)
}

func (ts *testServer) writeAssistantModel(t *testing.T, model assistantModel) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(ts.state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	source := "release"
	if model.Source != "" {
		source = model.Source
	}
	var icon, iconType any
	if model.Icon != nil {
		icon, iconType = model.Icon, model.IconType
	}
	_, err = raw.Exec(`INSERT INTO catalog_models (name, version, source, source_ref, digest, title, summary, category, nature, fragment, icon, icon_type, imported_at)
		VALUES (?, ?, ?, 'test', ?, ?, 'Un modèle d''essai.', ?, ?, ?, ?, ?, 1)`,
		model.Name, model.Version, source, model.Digest, model.Title, model.Category, model.Nature, model.modelFile(), icon, iconType)
	if err != nil {
		t.Fatal(err)
	}
}

// setBaseDomain pose le domaine de base de la machine, pour que l'adresse
// proposée soit <service>.<domaine> (D5).
func (ts *testServer) setBaseDomain(t *testing.T, machineID, domain string) {
	t.Helper()
	ts.execSQL(t, fmt.Sprintf(`UPDATE machines SET base_domain = '%s' WHERE id = '%s'`, domain, machineID))
}

// connectMachineWithRights enrôle une machine et la fait rapporter ses droits,
// comme deploySetupSession, sans y déclarer de service.
func connectMachineWithRights(t *testing.T, ts *testServer, name, id, rights string) {
	t.Helper()
	enrolled, _ := ts.enroll(t, name, id)
	session, err := ts.machines.Connect(context.Background(), enrolled, "192.0.2.2", "v0.0.1", rights, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	storetest.AnnounceKinds(t, ts.machines, enrolled.Agent.ID)
	if err := ts.machines.NoteRootDir(context.Background(), session.AgentID, "/srv/workspace"); err != nil {
		t.Fatal(err)
	}
}

// installRequest est le corps de POST /api/catalog/install, proposé : les noms
// que tape la personne (projet, environnement), pas des identifiants (P3).
// Les champs vides ne partent pas : c'est « sans y toucher ».
type installRequest struct {
	Model       string            `json:"model"`
	ModelDigest string            `json:"model_digest,omitempty"`
	MachineID   string            `json:"machine_id,omitempty"`
	Project     string            `json:"project,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Address     string            `json:"address,omitempty"`
	Name        string            `json:"name,omitempty"`
	Secrets     map[string]string `json:"secrets,omitempty"`
}

func (r installRequest) body(t *testing.T) string {
	t.Helper()
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// installAsOperator fait installer par la personne connectée.
func (ts *testServer) installAsOperator(t *testing.T, request installRequest) (*installedJSON, int, string) {
	t.Helper()
	got := callAPI(ts.Server, http.MethodPost, assistantInstallPath, request)
	if got.Code != http.StatusCreated {
		return nil, got.Code, got.Body.String()
	}
	var installed installedJSON
	decodeAPI(t, got, &installed)
	return &installed, got.Code, got.Body.String()
}

// mustInstall installe et exige le 201.
func (ts *testServer) mustInstall(t *testing.T, request installRequest) installedJSON {
	t.Helper()
	installed, code, body := ts.installAsOperator(t, request)
	if installed == nil {
		t.Fatalf("install %+v: %d %s, want 201", request, code, body)
	}
	return *installed
}

// directoryCounts : ce que l'annuaire contient, pour dire « rien n'a été
// écrit » ou « un projet de plus ».
type directoryCounts struct {
	projects, environments, services int
}

func (ts *testServer) directoryCounts(t *testing.T) directoryCounts {
	t.Helper()
	ctx := context.Background()
	projects, err := ts.reader.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	services, err := ts.reader.ListDeclaredServices(ctx, directory.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	counts := directoryCounts{projects: len(projects), services: len(services)}
	for _, project := range projects {
		counts.environments += len(project.Environments)
	}
	return counts
}

// projectNamed rend le projet de ce nom ; faux s'il n'existe pas.
func (ts *testServer) projectNamed(t *testing.T, name string) (directory.Project, bool) {
	t.Helper()
	projects, err := ts.reader.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range projects {
		if project.Name == name {
			return project, true
		}
	}
	return directory.Project{}, false
}

func (ts *testServer) declaredService(t *testing.T, id string) directory.Service {
	t.Helper()
	found, err := ts.reader.GetDeclaredService(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// wordpressModel : deux unités, un secret tiré sous deux noms (alias), pas de
// compte à saisir ; catégorie web.
func wordpressModel() assistantModel {
	return assistantModel{
		Name: "wordpress", Version: 2, Title: "WordPress", Category: "web", Nature: "application",
		Fragment: `service:
  units:
    - { name: app, image: docker.io/library/wordpress, version: "6.7.1", digest: "sha256:` + hex64("b") + `", expose: ["80"], data: [{ name: data, path: /var/www/html }] }
    - { name: db, image: docker.io/library/mariadb, version: "11.4.4", digest: "sha256:` + hex64("c") + `", data: [{ name: data, path: /var/lib/mysql }] }
  variables:
    - { name: MARIADB_PASSWORD, aliases: [WORDPRESS_DB_PASSWORD], birth: generated, generator: password, length: 32 }
`,
	}
}

// vaultwardenModel : un secret saisi et requis (le mot de passe du compte
// d'administration, R-D6-14 a) ; un facultatif.
func vaultwardenModel() assistantModel {
	return assistantModel{
		Name: "vaultwarden", Version: 2, Title: "Vaultwarden", Category: "security", Nature: "application",
		Fragment: `service:
  units:
    - { name: app, image: docker.io/vaultwarden/server, version: "1.32.7", digest: "sha256:` + hex64("e") + `", expose: ["80"], data: [{ name: data, path: /data }] }
  variables:
    - { name: ADMIN_PASSWORD, birth: typed, required: true }
    - { name: SMTP_PASSWORD, birth: typed, required: false }
`,
	}
}

// nextcloudModel : catégorie files (R-D6-12).
func nextcloudModel() assistantModel {
	return assistantModel{
		Name: "nextcloud", Version: 4, Title: "Nextcloud", Category: "files", Nature: "application",
		Fragment: `service:
  units:
    - { name: app, image: docker.io/library/nextcloud, version: "30.0.4", digest: "sha256:` + hex64("1") + `", expose: ["80"], data: [{ name: data, path: /var/www/html }] }
`,
	}
}

// infraModel : un outil d'infra, rangé dans « socle » (R-D6-7, R-D6-11).
func infraModel() assistantModel {
	return assistantModel{
		Name: "authelia", Version: 1, Title: "Authelia", Category: "security", Nature: "infra",
		Fragment: `service:
  units:
    - { name: app, image: docker.io/authelia/authelia, version: "4.38.17", digest: "sha256:` + hex64("3") + `", expose: ["9091"] }
`,
	}
}

func hex64(digit string) string {
	text := ""
	for len(text) < 64 {
		text += digit
	}
	return text
}

// callRawOperator joue une requête de l'opérateur avec un corps tel quel,
// même illisible : callAPI le réécrit en JSON.
func callRawOperator(ts *testServer, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	ts.Server.ServeHTTP(recorder, request)
	return recorder
}

func (ts *testServer) assistantForm(t *testing.T, model string, query url.Values) assistantFormJSON {
	t.Helper()
	got := callAPI(ts.Server, http.MethodGet, "/api/catalog/"+model+"/assistant?"+query.Encode(), nil)
	if got.Code != http.StatusOK {
		t.Fatalf("assistant of %s: %d %s", model, got.Code, got.Body.String())
	}
	var form assistantFormJSON
	decodeAPI(t, got, &form)
	return form
}
