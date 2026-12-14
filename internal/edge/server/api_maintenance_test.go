package server

import (
	"context"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	witnessPackage = "witness-package"
	witnessVersion = "9.9.9-witness1"
	witnessKernel  = "6.1.0-25-witness"
)

// maintenanceBench : une machine distante dont l'agent est connecté.
type maintenanceBench struct {
	*testServer
	machineID string
	session   string
}

func newMaintenanceBench(t *testing.T) maintenanceBench {
	t.Helper()
	server := newTestServer(t)
	enrolled, _ := server.enroll(t, "vps-paris-1", remoteID)
	session, err := server.machines.Connect(context.Background(), enrolled, "192.0.2.1", "v0.0.1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return maintenanceBench{testServer: server, machineID: remoteID, session: session.Token}
}

// freshReport est un relevé dont les listes datent de daysOld jours.
func freshReport(daysOld int) osupdate.Report {
	return osupdate.Report{
		PackageManager: osupdate.PackageManagerApt, Pending: 2, Security: 1,
		KernelRunning: witnessKernel, KernelInstalled: "6.1.0-26-witness",
		ListsRefreshedAt: testNow.Add(-time.Duration(daysOld) * 24 * time.Hour).Unix(),
		Packages: []osupdate.Package{
			{Name: witnessPackage, From: "1.0-1", To: witnessVersion, Security: true},
			{Name: "libc6", To: "2.36-9"},
		},
	}
}

func (b maintenanceBench) send(t *testing.T, report osupdate.Report) {
	t.Helper()
	signal := agentwire.SignalRequest{OSUpdates: &report}
	if got := b.agentPost(b.session, "/agent/signal", signal); got.Code != http.StatusNoContent {
		t.Fatalf("signal : %d %s", got.Code, got.Body.String())
	}
}

type maintenanceView struct {
	MachineID        string     `json:"machine_id"`
	State            string     `json:"state"`
	Reason           string     `json:"reason"`
	PackageManager   string     `json:"package_manager"`
	Pending          *int       `json:"pending"`
	Security         *int       `json:"security"`
	RebootRequired   *bool      `json:"reboot_required"`
	KernelRunning    string     `json:"kernel_running"`
	ListsRefreshedAt *time.Time `json:"lists_refreshed_at"`
	Packages         []struct {
		Name     string `json:"name"`
		To       string `json:"to"`
		Security bool   `json:"security"`
	} `json:"packages"`
}

func (b maintenanceBench) read(t *testing.T, bearer string) (maintenanceView, string) {
	t.Helper()
	path := "/api/machines/" + b.machineID + "/maintenance"
	got := callAPI(b.Server, http.MethodGet, path, nil)
	if bearer != "" {
		got = callBearerWith(b.Server, http.MethodGet, path, bearer, "")
	}
	if got.Code != http.StatusOK {
		t.Fatalf("entretien : %d %s", got.Code, got.Body.String())
	}
	var view maintenanceView
	decodePlainAPI(t, got, &view)
	return view, got.Body.String()
}

// R-E1-5 : des listes de 8 jours ne donnent aucun compte ; de 6 jours, si.
func TestR_E1_5_ListsOfEightDaysAreStaleAndGiveNoCount(t *testing.T) {
	bench := newMaintenanceBench(t)

	bench.send(t, freshReport(6))
	view, _ := bench.read(t, "")
	if view.State != "observed" || view.Pending == nil || *view.Pending != 2 || view.Security == nil || *view.Security != 1 || len(view.Packages) != 2 {
		t.Fatalf("listes de 6 jours : %+v", view)
	}

	bench.send(t, freshReport(8))
	view, body := bench.read(t, "")
	if view.State != "lists_stale" || view.Pending != nil || view.Security != nil || len(view.Packages) != 0 {
		t.Fatalf("listes de 8 jours : %s", body)
	}
	if view.ListsRefreshedAt == nil {
		t.Errorf("la date des listes sert à dire quoi rafraîchir : %s", body)
	}
	// Le noyau ne dépend pas d'apt : le redémarrage attendu reste dit.
	if view.RebootRequired == nil || !*view.RebootRequired {
		t.Errorf("redémarrage attendu : %s", body)
	}
}

// R-E1-6 : sans relevé, sans apt, ou apt en échec : « non observé », jamais un
// compte à zéro ni « à jour ».
func TestR_E1_6_NoReportNoAptOrAFailedAptIsNotObserved(t *testing.T) {
	bench := newMaintenanceBench(t)
	check := func(label string) {
		t.Helper()
		view, body := bench.read(t, "")
		if view.State != "not_observed" || view.Pending != nil || view.Security != nil || len(view.Packages) != 0 {
			t.Errorf("%s : %s", label, body)
		}
		if strings.Contains(body, "up_to_date") || strings.Contains(body, "à jour") {
			t.Errorf("%s : jamais « à jour » : %s", label, body)
		}
	}

	check("agent sans la section")
	bench.send(t, osupdate.Report{Packages: []osupdate.Package{}})
	check("système sans apt")
	bench.send(t, osupdate.Report{PackageManager: osupdate.PackageManagerApt, Failed: true, Reason: osupdate.ReasonAptFailed, Packages: []osupdate.Package{}})
	check("apt en échec")
	if view, _ := bench.read(t, ""); view.Reason != "apt_failed" {
		t.Errorf("la raison fermée est dite : %q", view.Reason)
	}
}

// Critère 5 d'E1 : un nom de paquet avec un caractère de contrôle refuse le
// relevé entier, sous la clé de refus de la section ; les autres sections du
// signal passent, et le relevé d'avant reste.
func TestR_E1_5_APackageNameWithAControlCharacterRefusesTheWholeReport(t *testing.T) {
	bench := newMaintenanceBench(t)
	bench.send(t, freshReport(1))

	hostile := freshReport(0)
	hostile.Packages[1].Name = "libc6\x1b[2J"
	got := signalAnnouncingSections(bench.testServer, bench.session, agentwire.SignalRequest{OSUpdates: &hostile})
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"os_updates":"bad_os_updates"`) {
		t.Fatalf("section refusée : %d %s", got.Code, got.Body.String())
	}
	view, _ := bench.read(t, "")
	if len(view.Packages) != 2 || view.Packages[0].Name != witnessPackage || view.Packages[1].Name != "libc6" {
		t.Errorf("rien du relevé refusé n'est gardé, le précédent reste : %+v", view.Packages)
	}
}

// R-E1-8 : un jeton en lecture lit la route ; aucune route d'écriture n'existe
// sous /maintenance.
func TestR_E1_8_ATokenReadsTheMaintenanceRouteAndNothingWritesIt(t *testing.T) {
	bench := newMaintenanceBench(t)
	bench.send(t, freshReport(1))
	bearer := bench.issueAPIToken(t, "lecteur")

	view, _ := bench.read(t, bearer)
	if view.State != "observed" || view.Pending == nil || *view.Pending != 2 {
		t.Fatalf("le jeton lit : %+v", view)
	}
	if !tokenAccessOf(http.MethodGet, "/api/machines/{id}/maintenance").isRead() {
		t.Error("la route n'est pas ouverte aux jetons")
	}
	if got := callBearerWith(bench.Server, http.MethodGet, "/api/machines/"+bastionID+"/maintenance", bearer, ""); got.Code != http.StatusNotFound {
		t.Errorf("machine inconnue : %d", got.Code)
	}
	if got := callBearerWith(bench.Server, http.MethodGet, "/api/machines/"+remoteID+"/maintenance", "kgk_"+strings.Repeat("0", 40), ""); got.Code != http.StatusUnauthorized {
		t.Errorf("jeton inconnu : %d", got.Code)
	}

	found := false
	for _, entry := range bench.Server.routes() {
		if !strings.HasSuffix(entry.pattern, "/maintenance") && !strings.Contains(entry.pattern, "/maintenance/") {
			continue
		}
		found = true
		if entry.method != http.MethodGet {
			t.Errorf("route d'écriture sous /maintenance : %s %s", entry.method, entry.pattern)
		}
	}
	if !found {
		t.Error("la route de lecture manque")
	}
	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodDelete} {
		got := callBearerWith(bench.Server, method, "/api/machines/"+remoteID+"/maintenance", bearer, "{}")
		if got.Code == http.StatusOK || got.Code == http.StatusNoContent || got.Code == http.StatusCreated {
			t.Errorf("%s sous /maintenance : %d", method, got.Code)
		}
	}
}

// R-E1-10 : noms de paquets, versions et noyaux viennent de dépôts tiers :
// déclarés champs de tiers au registre (source systemd_unit), la personne les
// lit tels quels, un jeton les reçoit marqués ; les comptes restent.
func TestR_E1_10_ThirdPartyFieldsAreDeclaredAndNeverReachATokenUnmarked(t *testing.T) {
	bench := newMaintenanceBench(t)
	bench.send(t, freshReport(1))

	// Témoin : la personne lit les trois, sans marque.
	_, operatorBody := bench.read(t, "")
	for _, witness := range []string{witnessPackage, witnessVersion, witnessKernel} {
		if !strings.Contains(operatorBody, witness) {
			t.Fatalf("la personne ne lit pas %q : %s", witness, operatorBody)
		}
	}
	if strings.Contains(operatorBody, "untrusted") {
		t.Errorf("la personne ne reçoit aucune marque : %s", operatorBody)
	}

	path := "/api/machines/" + bench.machineID + "/maintenance"
	got := callBearerWith(bench.Server, http.MethodGet, path, bench.issueAPIToken(t, "lecteur"), "")
	for _, witness := range []string{witnessPackage, witnessVersion, witnessKernel} {
		requireMarked(t, got, witness, untrusted.SystemdUnit)
	}
	var counts struct {
		Pending  *int `json:"pending"`
		Security *int `json:"security"`
		Packages []struct {
			Security bool `json:"security"`
		} `json:"packages"`
	}
	decodeAPI(t, got, &counts)
	if counts.Pending == nil || *counts.Pending != 2 || counts.Security == nil || *counts.Security != 1 || len(counts.Packages) != 2 || !counts.Packages[0].Security {
		t.Errorf("les comptes et le drapeau de sécurité, bornés, doivent rester sans marque : %s", got.Body.String())
	}
}

func TestMaintenance_UnknownMachineIs404ForTheOperator(t *testing.T) {
	bench := newMaintenanceBench(t)
	got := callAPI(bench.Server, http.MethodGet, "/api/machines/"+bastionID+"/maintenance", nil)
	if got.Code != http.StatusNotFound {
		t.Errorf("machine inconnue : %d", got.Code)
	}
}

// E1 §5 « Écran » : la liste Machines se trie par sécurité en attente ; elle la
// lit du même jugement que la route de l'entretien (maintenanceOf), donc nulle
// tant que le relevé n'est pas observed.
func TestE1_MachineListCarriesSecurityPendingOnlyWhenObserved(t *testing.T) {
	bench := newMaintenanceBench(t)
	securityPending := func() *int {
		t.Helper()
		got := callAPI(bench.Server, http.MethodGet, "/api/machines", nil)
		if got.Code != http.StatusOK {
			t.Fatalf("machines : %d %s", got.Code, got.Body.String())
		}
		var list struct {
			Machines []struct {
				ID              string `json:"id"`
				SecurityPending *int   `json:"security_pending"`
			} `json:"machines"`
		}
		decodeAPI(t, got, &list)
		for _, listed := range list.Machines {
			if listed.ID == bench.machineID {
				return listed.SecurityPending
			}
		}
		t.Fatalf("machine absente : %s", got.Body.String())
		return nil
	}

	if got := securityPending(); got != nil {
		t.Errorf("sans relevé : %d, attendu null", *got)
	}
	bench.send(t, freshReport(1))
	if got := securityPending(); got == nil || *got != 1 {
		t.Errorf("relevé frais : %v, attendu 1", got)
	}
	bench.send(t, freshReport(8))
	if got := securityPending(); got != nil {
		t.Errorf("listes de 8 jours : %d, attendu null (jamais zéro pour « on ne sait pas »)", *got)
	}
}
