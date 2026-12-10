package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// T06-35 (ARB-87) : les fichiers déclarés entrent par service.declare, aux
// deux portes ; Classify seul juge (un fichier est de niveau 2), la clé
// absente garde, la clé présente remplace.

const nginxPath = "/etc/nginx/nginx.conf"

var nginxContent = "server {\n  password {{" + brand.ID + ":DB_PASSWORD}}\n}\n"

// withFiles rend le corps de blog où la première unité porte ces fichiers
// (la clé files, liste vide comprise).
func withFiles(t *testing.T, definition directory.ServiceDefinition, files []map[string]string) string {
	t.Helper()
	return withUnitKeys(t, definition, 0, map[string]any{"files": files})
}

// seedFiles pose les fichiers de blog comme apply le fait : par l'annuaire.
func (b *declareBench) seedFiles(t *testing.T, files ...directory.FileDefinition) {
	t.Helper()
	seeded := b.blogDeclare
	seeded.Units = slices.Clone(seeded.Units)
	seeded.Units[0].Files = files
	if _, err := b.directory.UpdateService(context.Background(), b.blog, seeded); err != nil {
		t.Fatal(err)
	}
	b.blogDeclare = b.declaration(t, b.blog)
}

// seedSecret déclare la variable secrète DB_PASSWORD de blog, que
// nginxContent cite (R-D4-5), et relit la déclaration.
func (b *declareBench) seedSecret(t *testing.T) {
	t.Helper()
	seeded := b.blogDeclare
	seeded.Variables = append(slices.Clone(seeded.Variables), directory.Variable{
		Name: "DB_PASSWORD", Birth: directory.BirthTyped, Aliases: []string{}, Source: directory.SourceOperator,
	})
	if _, err := b.directory.UpdateService(context.Background(), b.blog, seeded); err != nil {
		t.Fatal(err)
	}
	b.blogDeclare = b.declaration(t, b.blog)
}

func (b *declareBench) declaredFiles(t *testing.T) []directory.FileDefinition {
	t.Helper()
	return b.declaration(t, b.blog).Units[0].Files
}

func (b *declareBench) requestDeclaration(t *testing.T, requestID string) *declarationJSON {
	t.Helper()
	for _, request := range b.pendingRequests(t) {
		if request.ID == requestID {
			if request.Declaration == nil {
				t.Fatalf("request %s has no declaration", requestID)
			}
			return request.Declaration
		}
	}
	t.Fatalf("request %s does not wait", requestID)
	return nil
}

func nginxFile(content string) []map[string]string {
	return []map[string]string{{"name": "nginx.conf", "path": nginxPath, "content": content}}
}

// R-D4-8 : un jeton qui ajoute un fichier reçoit 202 et une demande ;
// service_files est inchangé avant la confirmation ; la demande porte les
// deux contenus entiers et les noms cités ; confirmée, le fichier entre.
func TestR_D4_8_ATokenFileChangeIsARequestShowingTheDiff(t *testing.T) {
	b := newDeclareBench(t)
	b.seedSecret(t)

	reply := requireRequest(t, "added", b.update(b.bearer, b.blog, withFiles(t, b.blogDeclare, nginxFile(nginxContent))))
	if files := b.declaredFiles(t); len(files) != 0 {
		t.Fatalf("a file entered before the confirmation: %+v", files)
	}
	shown := b.requestDeclaration(t, reply.RequestID).Files
	want := declarationFileJSON{Unit: "app", Name: "nginx.conf", Path: nginxPath, Change: "added", After: nginxContent, Refs: []string{"DB_PASSWORD"}}
	if len(shown) != 1 || !shownFileEqual(shown[0], want) {
		t.Fatalf("the request shows %+v, want %+v", shown, want)
	}

	if got := b.confirmRequest(reply.RequestID); got.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	files := b.declaredFiles(t)
	if len(files) != 1 || files[0].Name != "nginx.conf" || files[0].Path != nginxPath || files[0].Content != nginxContent {
		t.Fatalf("the confirmed file: %+v", files)
	}

	// Changer le contenu : les deux contenus entiers.
	changedContent := strings.Replace(nginxContent, "server", "upstream", 1)
	reply = requireRequest(t, "changed", b.update(b.bearer, b.blog, withFiles(t, b.blogDeclare, nginxFile(changedContent))))
	if now := b.declaredFiles(t); len(now) != 1 || now[0].Content != nginxContent {
		t.Fatalf("a changed file entered before the confirmation: %+v", now)
	}
	shown = b.requestDeclaration(t, reply.RequestID).Files
	want = declarationFileJSON{Unit: "app", Name: "nginx.conf", Path: nginxPath, Change: "changed", Before: nginxContent, After: changedContent, Refs: []string{"DB_PASSWORD"}}
	if len(shown) != 1 || !shownFileEqual(shown[0], want) {
		t.Fatalf("the request shows %+v, want %+v", shown, want)
	}

	// Retirer par la liste vide.
	reply = requireRequest(t, "removed", b.update(b.bearer, b.blog, withFiles(t, b.blogDeclare, []map[string]string{})))
	shown = b.requestDeclaration(t, reply.RequestID).Files
	want = declarationFileJSON{Unit: "app", Name: "nginx.conf", Path: nginxPath, Change: "removed", Before: nginxContent, Refs: []string{"DB_PASSWORD"}}
	if len(shown) != 1 || !shownFileEqual(shown[0], want) {
		t.Fatalf("the request shows %+v, want %+v", shown, want)
	}
	if got := b.confirmRequest(reply.RequestID); got.Code != http.StatusOK {
		t.Fatalf("confirm removal: %d %s", got.Code, got.Body.String())
	}
	if files := b.declaredFiles(t); len(files) != 0 {
		t.Fatalf("the removed file stays: %+v", files)
	}
}

func shownFileEqual(got, want declarationFileJSON) bool {
	return got.Unit == want.Unit && got.Name == want.Name && got.Path == want.Path && got.Change == want.Change &&
		got.Before == want.Before && got.After == want.After && slices.Equal(got.Refs, want.Refs)
}

// R-GESTE-5 : aucun réglage de jeton ne lève le niveau 2 d'un fichier
// déclaré, ni pour un ajout, ni pour un retrait, ni pour le conf_dir.
func TestR_GESTE_5_ADeclaredFileIsLevelTwoForEveryToken(t *testing.T) {
	b := newDeclareBench(t)
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: "events {}\n"})
	bearers := map[string]string{"write token": b.bearer}
	for label, request := range everyTokenSetting() {
		bearer, _, err := b.apiTokens.Create(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		bearers[label] = bearer
	}
	bodies := map[string]string{
		"added":   withFiles(t, b.blogDeclare, append(nginxFile("events {}\n"), map[string]string{"name": "extra.conf", "path": "/etc/extra.conf", "content": "x\n"})),
		"changed": withFiles(t, b.blogDeclare, nginxFile("events { worker 1; }\n")),
		"removed": withFiles(t, b.blogDeclare, []map[string]string{}),
		"moved":   withFiles(t, b.blogDeclare, []map[string]string{{"name": "nginx.conf", "path": "/etc/other.conf", "content": "events {}\n"}}),
	}
	for change, body := range bodies {
		for setting, bearer := range bearers {
			requireRequest(t, setting+", "+change, b.update(bearer, b.blog, body))
		}
	}
	if files := b.declaredFiles(t); len(files) != 1 || files[0].Content != "events {}\n" || files[0].Path != nginxPath {
		t.Fatalf("a token changed a file without a confirmation: %+v", files)
	}
}

// Une clé files absente garde les fichiers : un jeton qui monte une version
// (niveau 1) n'a pas à les renvoyer, et n'en demande pas la confirmation.
func TestR_D4_8_ATokenThatOmitsFilesKeepsThem(t *testing.T) {
	b := newDeclareBench(t)
	b.seedSecret(t)
	b.seedFiles(t, directory.FileDefinition{Name: "nginx.conf", Path: nginxPath, Content: nginxContent})

	body := withUnitKeys(t, b.blogDeclare, 0, map[string]any{"version": "5.81"})
	var fields map[string]any
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	unit := fields["units"].([]any)[0].(map[string]any)
	if _, present := unit["files"]; !present {
		t.Fatal("the body does not carry the files: the test omits nothing")
	}
	delete(unit, "files")
	omitted, _ := json.Marshal(fields)
	body = string(omitted)
	if got := b.update(b.bearer, b.blog, body); got.Code != http.StatusOK {
		t.Fatalf("version without files: %d %s, want 200", got.Code, got.Body.String())
	}
	now := b.declaration(t, b.blog)
	if now.Units[0].Version != "5.81" || len(now.Units[0].Files) != 1 || now.Units[0].Files[0].Content != nginxContent {
		t.Fatalf("the files did not stay: %+v", now.Units[0])
	}
	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Fatalf("omitting files filed a request: %+v", pending)
	}
}

// Le conf_dir seul remplace le dossier et garde les fichiers ; il est de
// niveau 2.
func TestR_D4_8_AConfDirAloneIsALevel2ChangeThatKeepsTheFiles(t *testing.T) {
	b := newDeclareBench(t)
	b.seedConfDir(t, "/etc/app", directory.FileDefinition{Name: "app.conf", Content: "a\n"})

	reply := requireRequest(t, "conf_dir", b.update(b.bearer, b.blog, withUnitKeys(t, b.blogDeclare, 0, map[string]any{"conf_dir": "/etc/other"})))
	if now := b.declaration(t, b.blog).Units[0]; now.ConfDir != "/etc/app" {
		t.Fatalf("the conf_dir moved before the confirmation: %q", now.ConfDir)
	}
	if got := b.confirmRequest(reply.RequestID); got.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", got.Code, got.Body.String())
	}
	now := b.declaration(t, b.blog).Units[0]
	if now.ConfDir != "/etc/other" || len(now.Files) != 1 || now.Files[0].Content != "a\n" {
		t.Fatalf("after the confirmation: %+v", now)
	}
}

func (b *declareBench) seedConfDir(t *testing.T, dir string, files ...directory.FileDefinition) {
	t.Helper()
	seeded := b.declaration(t, b.blog)
	seeded.Units[0].Files, seeded.Units[0].ConfDir = files, dir
	if _, err := b.directory.UpdateService(context.Background(), b.blog, seeded); err != nil {
		t.Fatal(err)
	}
	b.blogDeclare = b.declaration(t, b.blog)
}

// Le contenu montré garde ses lignes et perd ce qui trompe l'œil : une marque
// bidi ou un échappement devient U+FFFD (Trojan Source).
func TestR_D4_8_AShownFileKeepsItsLinesAndLosesWhatDeceives(t *testing.T) {
	b := newDeclareBench(t)
	hostile := "line one\r\n\tline\u202e two\x1b[31m\nlast\n"
	reply := requireRequest(t, "hostile", b.update(b.bearer, b.blog, withFiles(t, b.blogDeclare, nginxFile(hostile))))
	shown := b.requestDeclaration(t, reply.RequestID).Files
	if len(shown) != 1 || shown[0].After != "line one\r\n\tline� two�[31m\nlast\n" {
		t.Fatalf("shown: %q", shown)
	}
}

// Le sha256 est celui du serveur : un corps qui le porte est refusé (champ
// inconnu), il ne se lit jamais.
func TestR_D4_8_TheDigestIsNeverReadFromTheBody(t *testing.T) {
	b := newDeclareBench(t)
	forged := []map[string]string{{"name": "nginx.conf", "path": nginxPath, "content": "x\n", "sha256": strings.Repeat("0", 64)}}
	if got := b.update(b.bearer, b.blog, withFiles(t, b.blogDeclare, forged)); got.Code != http.StatusBadRequest {
		t.Fatalf("forged digest: %d %s, want 400", got.Code, got.Body.String())
	}
	if pending := b.pendingRequests(t); len(pending) != 0 {
		t.Fatalf("a refused body filed a request: %+v", pending)
	}
}

// La borne du corps de service.declare est celle d'apply : deux fichiers de
// 60 Kio passent à la porte, au handler et au rejeu ; au-delà de la borne du
// manifeste, 400.
func TestR_D4_8_TheDeclareBodyIsReadWithTheBoundOfApply(t *testing.T) {
	b := newDeclareBench(t)
	big := strings.Repeat("a", 60<<10)
	two := []map[string]string{
		{"name": "one.conf", "path": "/etc/one.conf", "content": big},
		{"name": "two.conf", "path": "/etc/two.conf", "content": big},
	}
	body := withFiles(t, b.blogDeclare, two)
	if len(body) <= maxAPIBody {
		t.Fatalf("the body (%d bytes) does not pass the form bound: the test proves nothing", len(body))
	}
	reply := requireRequest(t, "two big files", b.update(b.bearer, b.blog, body))
	if got := b.confirmRequest(reply.RequestID); got.Code != http.StatusOK {
		t.Fatalf("replay: %d %s", got.Code, got.Body.String())
	}
	if files := b.declaredFiles(t); len(files) != 2 {
		t.Fatalf("the replayed files: %d", len(files))
	}
	if got := b.operatorUpdate(t, body); got.Code != http.StatusOK {
		t.Fatalf("operator, same body: %d %s", got.Code, got.Body.String())
	}

	tooBig := withFiles(t, b.blogDeclare, []map[string]string{{"name": "x.conf", "path": "/etc/x.conf", "content": strings.Repeat("a", maxManifestRequest)}})
	if got := b.update(b.bearer, b.blog, tooBig); got.Code != http.StatusBadRequest {
		t.Fatalf("a body past the bound of apply: %d, want 400", got.Code)
	}

	// Les autres verbes gardent la borne d'un formulaire. Ce verbe de niveau 2
	// dépose une demande sans que son handler relise le corps : seule la porte
	// peut refuser celui-ci, plus grand que maxAPIBody.
	proxmox := proxmoxTokenBench(t)
	snapshots, _ := proxmox.issueWriteToken(t, "agent", "proxmox.vm.snapshot_delete")
	formTooBig := `{"snapshot":"` + strings.Repeat("a", maxAPIBody) + `"}`
	if got := postGuestVerb(proxmox, snapshots, stoppedVMID, "snapshot-delete", formTooBig); got.Code != http.StatusBadRequest || errorCode(t, got) != codeBadJSON {
		t.Fatalf("another verb past the form bound: %d %s, want 400 %s", got.Code, got.Body.String(), codeBadJSON)
	}
}
