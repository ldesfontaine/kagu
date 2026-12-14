package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
)

// La forme de réponse, relue par les tests ; les types du serveur ont les leurs.
type wantCatalogList struct {
	// Les quatre catégories du filtre, dans l'ordre d'affichage : le serveur
	// les dit, le front ne les recopie pas.
	Categories []string           `json:"categories"`
	Models     []wantCatalogEntry `json:"models"`
}

type wantCatalogEntry struct {
	Name     string          `json:"name"`
	Version  int             `json:"version"`
	Title    string          `json:"title"`
	Summary  string          `json:"summary"`
	Category string          `json:"category"`
	Nature   string          `json:"nature"`
	Source   string          `json:"source"` // release | import
	Adds     *wantCatalogAdd `json:"adds,omitempty"`
}

type wantCatalogDetail struct {
	wantCatalogEntry
}

type wantCatalogAdd struct {
	Units []struct {
		Name    string `json:"name"`
		Image   string `json:"image"`
		Version string `json:"version"`
	} `json:"units"`
	Memory *struct {
		Needed     int64  `json:"needed"`
		LowestFree *int64 `json:"lowest_free"`
		Level      string `json:"level"` // none | fits | tight | over | unknown
	} `json:"memory"`
	Disk *struct {
		Needed  int64  `json:"needed"`
		Free    *int64 `json:"free"`
		Blocked bool   `json:"blocked"`
		Reason  string `json:"reason"`
	} `json:"disk"`
	Folders []string `json:"folders"`
	Ports   []struct {
		Published int `json:"published"`
		Target    int `json:"target"`
	} `json:"ports"`
	Address struct {
		Kind string `json:"kind"` // url | port
		URL  string `json:"url"`
		Port int    `json:"port"`
	} `json:"address"`
	Backup struct {
		State string `json:"state"` // none | planned
	} `json:"backup"`
	Variables *struct {
		Drawn []string `json:"drawn"`
		Asked []string `json:"asked"`
	} `json:"variables"`
	Refusal string `json:"refusal"`
}

func (ts *testServer) catalogDetail(t *testing.T, name, machineID string) wantCatalogDetail {
	t.Helper()
	path := "/api/catalog/" + url.PathEscape(name)
	if machineID != "" {
		path += "?machine=" + url.QueryEscape(machineID)
	}
	got := callAPI(ts.Server, http.MethodGet, path, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("GET %s : %d %s", path, got.Code, got.Body.String())
	}
	var detail wantCatalogDetail
	decodeAPI(t, got, &detail)
	if detail.Adds == nil {
		t.Fatalf("GET %s : pas de « ce que ça ajoute » : %s", path, got.Body.String())
	}
	return detail
}

// seedMachineForCatalog : une machine distante observée, et ses échantillons.
func (ts *testServer) seedMachineForCatalog(t *testing.T) {
	t.Helper()
	ts.enroll(t, "vps-1", remoteID)
	ts.signaledAt(t, remoteID, testNow)
}

// --- Les routes ---

// Niveau 0 : une session lit un catalogue vide (200, JSON, aucune carte) ;
// ce n'est pas la page du front.
func TestR_D6_9_TheCatalogListAnswersJSONWhenEmpty(t *testing.T) {
	server := newTestServer(t)
	got := callAPI(server.Server, http.MethodGet, "/api/catalog", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("GET /api/catalog : %d %s", got.Code, got.Body.String())
	}
	var list wantCatalogList
	decodeAPI(t, got, &list)
	if len(list.Models) != 0 {
		t.Fatalf("catalogue vide : %+v", list.Models)
	}
	if want := []string{"files", "web", "tools", "security"}; !slices.Equal(list.Categories, want) {
		t.Fatalf("filtre = %v, want %v (les quatre de D6 §5, dans l'ordre)", list.Categories, want)
	}
}

func TestR_D6_9_AnUnknownModelIs404WithAKey(t *testing.T) {
	server := newTestServer(t)
	got := callAPI(server.Server, http.MethodGet, "/api/catalog/nope", nil)
	if got.Code != http.StatusNotFound || errorCode(t, got) != "catalog.model_not_found" {
		t.Fatalf("GET /api/catalog/nope : %d %s, want 404 catalog.model_not_found", got.Code, got.Body.String())
	}
}

// Un nom qui n'a pas la forme d'un modèle ne traverse rien : 400 (la garde de
// chemin) ou 404, jamais 200 ni 500.
func TestR_D6_9_AHostileModelNameReadsNothing(t *testing.T) {
	server := newTestServer(t)
	for _, name := range []string{"..%2f..%2fetc", "NEXTCLOUD", "a%00b", "x%20y", "%e2%80%ae", "a%2fb"} {
		got := callAPI(server.Server, http.MethodGet, "/api/catalog/"+name, nil)
		if got.Code != http.StatusNotFound && got.Code != http.StatusBadRequest {
			t.Errorf("GET /api/catalog/%s : %d %s, want 400 ou 404", name, got.Code, got.Body.String())
		}
	}
}

// R-A4-15, R-D6-13 : un jeton lit la liste et la fiche, les textes d'un modèle
// importé y sortent marqués model_text ; lire n'écrit rien, un modèle inconnu
// est un 404.
func TestR_D6_9_ATokenReadsTheCatalogAndNothingIsWritten(t *testing.T) {
	server := newTestServer(t)
	bearer := server.issueAPIToken(t, "mcp-maison")
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))
	callBearer(server.Server, "/api/counts", bearer)

	before := testkit.DumpDatabase(t, server.state.Name())
	for path, want := range map[string]int{"/api/catalog": http.StatusOK, "/api/catalog/nextcloud": http.StatusOK, "/api/catalog/nope": http.StatusNotFound} {
		if got := callBearer(server.Server, path, bearer); got.Code != want {
			t.Fatalf("jeton, GET %s : %d %s, want %d", path, got.Code, got.Body.String(), want)
		}
	}
	if after := testkit.DumpDatabase(t, server.state.Name()); after != before {
		t.Fatal("une lecture du catalogue par jeton a changé la base")
	}
}

// --- La grille ---

// Un import alpha@5 posé avant l'officiel alpha@2 reste en base, écarté :
// la grille et la fiche montrent l'officiel, jamais l'import (R-D6-4).
func TestR_D6_4_AnImportSetAsideIsNeitherListedNorShown(t *testing.T) {
	server := newTestServer(t)
	imported := modelNeeding("alpha", 128<<20, gibibyte)
	imported.Version, imported.Source = 5, "import"
	official := modelNeeding("alpha", 128<<20, gibibyte)
	official.Version = 2
	for _, row := range []seededModel{imported, official} {
		server.seedCatalogModel(t, row)
	}

	got := callAPI(server.Server, http.MethodGet, "/api/catalog", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	var list wantCatalogList
	decodeAPI(t, got, &list)
	if len(list.Models) != 1 {
		t.Fatalf("cartes = %+v, want une seule carte alpha", list.Models)
	}
	if card := list.Models[0]; card.Name != "alpha" || card.Version != 2 || card.Source != "release" {
		t.Errorf("carte = %s@%d (%s), want alpha@2 (release)", card.Name, card.Version, card.Source)
	}

	detail := server.catalogDetail(t, "alpha", "")
	if detail.Version != 2 || detail.Source != "release" {
		t.Errorf("fiche = alpha@%d (%s), want alpha@2 (release)", detail.Version, detail.Source)
	}
}

func TestCatalogGridShowsTheNewestVersionOfEachModelOfficialOrImported(t *testing.T) {
	server := newTestServer(t)
	older := modelNeeding("nextcloud", gibibyte, gibibyte)
	older.Version = 4
	newer := modelNeeding("nextcloud", gibibyte, gibibyte)
	newer.Version = 5
	vault := modelNeeding("vaultwarden", 128<<20, gibibyte)
	vault.Category = "security"
	mine := modelNeeding("mon-outil", 128<<20, gibibyte)
	mine.Source, mine.Category = "import", "tools"
	for _, row := range []seededModel{older, newer, vault, mine} {
		server.seedCatalogModel(t, row)
	}

	got := callAPI(server.Server, http.MethodGet, "/api/catalog", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}
	var list wantCatalogList
	decodeAPI(t, got, &list)
	var names []string
	for _, model := range list.Models {
		names = append(names, model.Name)
		if model.Adds != nil {
			t.Errorf("%s : la liste ne porte pas « ce que ça ajoute » (une fiche, une machine)", model.Name)
		}
		if model.Name == "nextcloud" && model.Version != 5 {
			t.Errorf("nextcloud en version %d, want 5", model.Version)
		}
		if model.Name == "mon-outil" && model.Source != "import" {
			t.Errorf("mon-outil : source %q, want import", model.Source)
		}
		if model.Name == "vaultwarden" && model.Source != "release" {
			t.Errorf("vaultwarden : source %q, want release", model.Source)
		}
	}
	if want := []string{"mon-outil", "nextcloud", "vaultwarden"}; !slices.Equal(names, want) {
		t.Fatalf("modèles = %v, want %v (une carte par nom, par ordre de nom)", names, want)
	}
}

// --- R-D6-9, par l'API ---

// Le cas du ticket : la machine a 6 Gio libres maintenant mais 1,4 Gio au plus
// bas sur 24 h ; un modèle à 1 Gio est orange, sans rien de bloqué.
func TestR_D6_9_AModelOfOneGibOnAMachineAtOnePointFourGibLowestIsOrangeAndNotBlocked(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	lowest := gibibyte * 14 / 10
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-20*time.Hour), lowest, 14*gibibyte)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 6*gibibyte, 14*gibibyte)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", remoteID).Adds
	if adds.Memory == nil || adds.Memory.Level != "tight" {
		t.Fatalf("mémoire = %+v, want tight (orange)", adds.Memory)
	}
	if adds.Memory.LowestFree == nil || *adds.Memory.LowestFree != lowest {
		t.Fatalf("plus bas libre = %v, want %d : la lecture est celle du brut sur 24 h, pas le libre d'à présent", adds.Memory.LowestFree, lowest)
	}
	if adds.Disk == nil || adds.Disk.Blocked {
		t.Fatalf("disque = %+v : rien de bloqué", adds.Disk)
	}
}

func TestR_D6_9_AModelBeyondTheFreeMemoryIsRedAndNotBlocked(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-20*time.Hour), gibibyte*14/10, 14*gibibyte)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 6*gibibyte, 14*gibibyte)
	server.seedCatalogModel(t, modelNeeding("immich", 2*gibibyte, 10*gibibyte))

	adds := server.catalogDetail(t, "immich", remoteID).Adds
	if adds.Memory == nil || adds.Memory.Level != "over" {
		t.Fatalf("mémoire = %+v, want over (rouge)", adds.Memory)
	}
	if adds.Disk == nil || adds.Disk.Blocked || adds.Disk.Reason != "" {
		t.Fatalf("disque = %+v : la mémoire rouge ne bloque pas", adds.Disk)
	}
}

// Le creux de la mémoire se lit dans le brut : une heure agrégée avant la
// lecture (étage horaire, moyennes) ne le cache pas. Le banc du store tient
// la requête ; celui-ci tient qu'elle est celle que la route appelle.
func TestR_D6_9_TheRouteReadsTheDipEvenAfterTheHourWasAggregated(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	hour := testNow.Add(-5 * time.Hour).Truncate(time.Hour)
	for step, free := range []int64{7 * gibibyte, 512 << 20, 7 * gibibyte, 7 * gibibyte} {
		server.recordMemoryAndDisk(t, remoteID, hour.Add(time.Duration(step+1)*10*time.Second), free, 14*gibibyte)
	}
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 7*gibibyte, 14*gibibyte)
	if err := server.db.RollupHourly(t.Context(), hour, hour.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", remoteID).Adds
	if adds.Memory == nil || adds.Memory.Level != "over" {
		t.Fatalf("mémoire = %+v, want over : 1 Gio demandé, 512 Mio au plus bas", adds.Memory)
	}
}

// Seul le disque sous 2 Gio libres bloque, avec la raison de l'agent.
func TestR_D6_9_TheDiskUnderTwoGibMinusOneByteBlocksWithItsReason(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 6*gibibyte, 2*gibibyte-1)
	server.seedCatalogModel(t, modelNeeding("vaultwarden", 128<<20, gibibyte))

	adds := server.catalogDetail(t, "vaultwarden", remoteID).Adds
	if adds.Disk == nil || !adds.Disk.Blocked {
		t.Fatalf("disque = %+v, want bloqué à 2 Gio − 1 octet libres", adds.Disk)
	}
	if adds.Disk.Reason != "disk_full" {
		t.Fatalf("raison %q, want disk_full (la clé de l'agent, pas une copie)", adds.Disk.Reason)
	}
	if adds.Memory == nil || adds.Memory.Level != "fits" {
		t.Fatalf("mémoire = %+v : le blocage du disque ne change pas la ligne mémoire", adds.Memory)
	}
}

func TestR_D6_9_TheDiskAtExactlyTwoGibIsNotBlocked(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 6*gibibyte, 2*gibibyte)
	server.seedCatalogModel(t, modelNeeding("vaultwarden", 128<<20, gibibyte))

	adds := server.catalogDetail(t, "vaultwarden", remoteID).Adds
	if adds.Disk == nil || adds.Disk.Blocked || adds.Disk.Reason != "" {
		t.Fatalf("disque = %+v, want non bloqué à 2 Gio libres exactement", adds.Disk)
	}
}

// « inconnu » : un dernier échantillon vieux de cinq minutes (> 90 s) n'est
// pas le libre d'aujourd'hui ; un disque de 1 Mio libre dans cet échantillon
// ne bloque pas non plus, l'agent jugera au déploiement.
func TestR_D6_9_AMachineWithoutAFreshSampleIsUnknownAndNothingIsBlocked(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-5*time.Minute), 100<<20, 1<<20)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", remoteID).Adds
	if adds.Memory == nil || adds.Memory.Level != "unknown" || adds.Memory.LowestFree != nil {
		t.Fatalf("mémoire = %+v, want unknown sans valeur", adds.Memory)
	}
	if adds.Disk == nil || adds.Disk.Blocked || adds.Disk.Free != nil {
		t.Fatalf("disque = %+v, want inconnu et non bloqué", adds.Disk)
	}
}

func TestR_D6_9_AMachineThatNeverMeasuredIsUnknown(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", remoteID).Adds
	if adds.Memory == nil || adds.Memory.Level != "unknown" || adds.Disk == nil || adds.Disk.Blocked {
		t.Fatalf("mémoire = %+v, disque = %+v, want inconnu et non bloqué", adds.Memory, adds.Disk)
	}
}

// --- R-SAUV-5 ---

// Sans destination de sauvegarde, la ligne dit « sans sauvegarde » : l'API en
// rend l'état (« none »), le front le met en mots avec le catalogue de langue.
func TestR_SAUV_5_WithoutADestinationTheModelHasNoBackup(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 6*gibibyte, 14*gibibyte)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", remoteID).Adds
	if adds.Backup.State != "none" {
		t.Fatalf("sauvegarde = %q, want none (aucune destination n'existe)", adds.Backup.State)
	}
}

// Sans machine non plus : la ligne ne dépend pas de la machine choisie tant
// qu'aucune destination n'existe.
func TestR_SAUV_5_TheBackupLineDoesNotNeedAMachine(t *testing.T) {
	server := newTestServer(t)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", "").Adds
	if adds.Backup.State != "none" {
		t.Fatalf("sauvegarde = %q, want none", adds.Backup.State)
	}
}

// --- Le reste de « Ce que ça ajoute » ---

// Unités, images, dossiers, ports publiés : lus du plan d'`apply` sur le
// fragment, sans machine.
func TestCatalogDetailListsUnitsFoldersPortsAndVariablesWithoutAMachine(t *testing.T) {
	server := newTestServer(t)
	server.seedCatalogModel(t, modelNeeding("forgejo", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "forgejo", "").Adds
	var units []string
	for _, unit := range adds.Units {
		units = append(units, unit.Name+" "+unit.Image+" "+unit.Version)
	}
	want := []string{"app docker.io/example/app 1.2.3", "db docker.io/library/postgres 16.4"}
	if !slices.Equal(units, want) {
		t.Fatalf("unités = %v, want %v", units, want)
	}
	if len(adds.Ports) != 1 || adds.Ports[0].Published != 2222 || adds.Ports[0].Target != 22 {
		t.Fatalf("ports publiés = %+v, want 2222 → 22", adds.Ports)
	}
	if !slices.Equal(adds.Folders, []string{"data/app", "data/db"}) {
		t.Fatalf("dossiers = %v, want data/app et data/db", adds.Folders)
	}
	if adds.Memory != nil || adds.Disk != nil {
		t.Fatalf("sans machine, ni mémoire ni disque : %+v %+v", adds.Memory, adds.Disk)
	}
	// Le modèle n'a pas de `variables:` : la ligne est là, vide et explicite
	// (deux listes présentes, pas absentes).
	if adds.Variables == nil || adds.Variables.Drawn == nil || adds.Variables.Asked == nil ||
		len(adds.Variables.Drawn) != 0 || len(adds.Variables.Asked) != 0 {
		t.Fatalf("variables = %+v, want les listes tirées et à saisir présentes et vides", adds.Variables)
	}
}

// Une machine inconnue est un 404, pas une fiche sans ses lignes.
func TestCatalogDetailOfAnUnknownMachineIs404(t *testing.T) {
	server := newTestServer(t)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))
	got := callAPI(server.Server, http.MethodGet, "/api/catalog/nextcloud?machine=machine-inconnue", nil)
	if got.Code != http.StatusNotFound {
		t.Fatalf("%d %s, want 404", got.Code, got.Body.String())
	}
}

// Sans proxy, « joignable par le port » : le premier libre à partir de 8081,
// jamais 8080 (R-ADR-7), même quand 8080 est libre. Le banc seedContainers
// publie 8080 : ni l'un ni l'autre ne le fait choisir.
func TestCatalogAddressWithoutAProxyIsTheFirstFreePortFrom8081(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.seedContainers(t)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))

	adds := server.catalogDetail(t, "nextcloud", remoteID).Adds
	if adds.Address.Kind != "port" || adds.Address.Port != 8081 {
		t.Fatalf("adresse = %+v, want le port 8081", adds.Address)
	}
}

// --- Rien n'est écrit ---

// GET /api/catalog/{name} ne change aucune table : la base entière, relue
// avant et après (une session déjà touchée), est identique.
func TestCatalogDetailChangesNoTable(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.recordMemoryAndDisk(t, remoteID, testNow.Add(-10*time.Second), 6*gibibyte, 14*gibibyte)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))
	// Une première lecture pose ce qu'une session pose d'elle-même (sa dernière
	// activité) ; la mesure vient après.
	if got := callAPI(server.Server, http.MethodGet, "/api/counts", nil); got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body.String())
	}

	before := testkit.DumpDatabase(t, server.state.Name())
	for _, path := range []string{"/api/catalog", "/api/catalog/nextcloud", "/api/catalog/nextcloud?machine=" + remoteID, "/api/catalog/nope"} {
		callAPI(server.Server, http.MethodGet, path, nil)
	}
	if after := testkit.DumpDatabase(t, server.state.Name()); after != before {
		t.Fatal("une lecture du catalogue a changé la base (un jugement ne s'écrit pas)")
	}
}

// Un modèle que le plan d'apply refuserait sur cette machine (ici, le projet
// Compose du nextcloud déclaré porte déjà son nom) rend le refus du plan, jamais une fiche qui promet ce
// que l'installation refuserait.
func TestCatalogDetailTheApplyPlanRefusalIsRendered(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	server.seedDirectory(t)
	server.seedCatalogModel(t, modelNeeding("nextcloud", gibibyte, gibibyte))
	// La fiche reste rendue (200, titre, résumé) ; le refus du plan est dans adds.
	detail := server.catalogDetail(t, "nextcloud", remoteID)
	if detail.Title == "" || detail.Name != "nextcloud" {
		t.Fatalf("fiche = %+v, want la carte du modèle rendue malgré le refus", detail.wantCatalogEntry)
	}
	if detail.Adds.Refusal != "directory.compose_service_taken" {
		t.Fatalf("refus = %q, want directory.compose_service_taken (le plan d'apply refuse le nom)", detail.Adds.Refusal)
	}
	if len(detail.Adds.Units) != 0 {
		t.Fatalf("unités = %+v, want aucune : le plan refuse", detail.Adds.Units)
	}
}

// Avec un proxy et un domaine de base, la fiche dit l'adresse que le service
// recevra une fois rangé comme le plan l'range : un modèle d'application
// <nom>.<base>, un outil d'infra (rangé au socle) socle-<nom>.<base>.
func TestCatalogAddressWithAProxyIsTheOneTheShelvedServiceReceives(t *testing.T) {
	server := newTestServer(t)
	server.seedMachineForCatalog(t)
	if got := callAPI(server.Server, http.MethodPut, machinePath(remoteID, baseDomainPath), map[string]any{"base_domain": "example.org"}); got.Code != http.StatusOK {
		t.Fatalf("domaine de base : %d %s", got.Code, got.Body.String())
	}
	proxy := directory.ServiceDefinition{
		MachineID: remoteID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Provides: []directory.Capability{directory.CapabilityTLS, directory.CapabilityProxy},
		Units:    []directory.UnitDefinition{{Name: "caddy", Version: "2.8.4", SystemdUnit: "caddy.service", Ports: []string{"80/tcp", "443"}}},
	}
	if _, err := server.directory.CreateService(context.Background(), proxy); err != nil {
		t.Fatal(err)
	}
	application := modelNeeding("nextcloud", gibibyte, gibibyte)
	infra := modelNeeding("authelia", gibibyte, gibibyte)
	infra.Nature = "infra"
	server.seedCatalogModel(t, application)
	server.seedCatalogModel(t, infra)

	for name, want := range map[string]string{"nextcloud": "nextcloud.example.org", "authelia": "socle-authelia.example.org"} {
		adds := server.catalogDetail(t, name, remoteID).Adds
		if adds.Address.Kind != "url" || adds.Address.URL != want {
			t.Fatalf("%s : adresse = %+v, want l'adresse %s du service rangé", name, adds.Address, want)
		}
	}
}
