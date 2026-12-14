package server

import (
	"context"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	witnessAccount = "witnessacct"
	witnessComment = "WITNESS-KEY-COMMENT"
)

// exposureBench : une machine distante dont l'agent est connecté.
type exposureBench struct {
	*testServer
	machineID string
	session   string
}

func newExposureBench(t *testing.T, machineID string) exposureBench {
	t.Helper()
	server := newTestServer(t)
	enrolled, _ := server.enroll(t, "vps-paris-1", machineID)
	session, err := server.machines.Connect(context.Background(), enrolled, "192.0.2.1", "v0.0.1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return exposureBench{testServer: server, machineID: machineID, session: session.Token}
}

// report envoie un relevé des ports à l'écoute, comme l'agent le fait, sans
// date de lecture (un agent d'avant : chaque rapport compte).
func (b exposureBench) report(t *testing.T, listening ...hostconn.Listener) {
	t.Helper()
	b.reportRead(t, time.Time{}, listening...)
}

// reportRead : le même relevé, daté de sa lecture comme l'agent le date.
func (b exposureBench) reportRead(t *testing.T, readAt time.Time, listening ...hostconn.Listener) {
	t.Helper()
	if listening == nil {
		listening = []hostconn.Listener{}
	}
	signal := agentwire.SignalRequest{HostConnections: &hostconn.Report{Available: true, Connections: []hostconn.Connection{}, Listening: &listening, ReadAt: readAt}}
	b.send(t, signal)
}

// reportWithoutPorts : un rapport sans la clé « listening » (agent d'avant,
// table illisible).
func (b exposureBench) reportWithoutPorts(t *testing.T) {
	t.Helper()
	b.send(t, agentwire.SignalRequest{HostConnections: &hostconn.Report{Available: true, Connections: []hostconn.Connection{}}})
}

func (b exposureBench) send(t *testing.T, signal agentwire.SignalRequest) {
	t.Helper()
	if got := b.agentPost(b.session, "/agent/signal", signal); got.Code != http.StatusNoContent {
		t.Fatalf("signal : %d %s", got.Code, got.Body.String())
	}
}

type exposureView struct {
	MachineID     string `json:"machine_id"`
	PortsObserved bool   `json:"ports_observed"`
	Ports         []struct {
		Port        int    `json:"port"`
		Protocol    string `json:"protocol"`
		Reach       string `json:"reach"`
		Account     string `json:"account"`
		Verdict     string `json:"verdict"`
		SeenCount   int    `json:"seen_count"`
		ExplainedBy struct {
			Kind        string `json:"kind"`
			ServiceID   string `json:"service_id"`
			ServiceName string `json:"service_name"`
		} `json:"explained_by"`
	} `json:"ports"`
	SSH struct {
		Accounts []struct {
			Name string `json:"name"`
			Keys []struct {
				Fingerprint string `json:"fingerprint"`
				Comment     string `json:"comment"`
			} `json:"keys"`
		} `json:"accounts"`
	} `json:"ssh"`
}

func (b exposureBench) read(t *testing.T, bearer string) (exposureView, string) {
	t.Helper()
	path := "/api/machines/" + b.machineID + "/exposure"
	var got = callAPI(b.Server, http.MethodGet, path, nil)
	if bearer != "" {
		got = callBearerWith(b.Server, http.MethodGet, path, bearer, "")
	}
	if got.Code != http.StatusOK {
		t.Fatalf("exposition : %d %s", got.Code, got.Body.String())
	}
	var view exposureView
	decodePlainAPI(t, got, &view)
	return view, got.Body.String()
}

func (v exposureView) port(t *testing.T, number int) (explained string, serviceID string) {
	t.Helper()
	for _, port := range v.Ports {
		if port.Port == number {
			return port.ExplainedBy.Kind, port.ExplainedBy.ServiceID
		}
	}
	t.Fatalf("le port %d n'est pas rendu : %+v", number, v.Ports)
	return "", ""
}

// portAt : l'explication du port à cette portée, quand le même numéro écoute
// à plusieurs.
func (v exposureView) portAt(t *testing.T, number int, reach string) (explained string) {
	t.Helper()
	for _, port := range v.Ports {
		if port.Port == number && port.Reach == reach {
			return port.ExplainedBy.Kind
		}
	}
	t.Fatalf("le port %d (%s) n'est pas rendu : %+v", number, reach, v.Ports)
	return ""
}

// R-E2-1 : un port publié par un service déclaré est expliqué par lui ; le même
// port lancé à la main ne l'est pas ; le port de l'interface l'est, sur la
// machine de Kagu seulement.
func TestR_E2_1_APublishedPortIsExplainedByItsServiceAndAHandStartedOneIsNot(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	dashboard := bench.seedPublishingService(t, "3001:3000")
	bench.report(t,
		hostconn.Listener{Port: 3001, Reach: hostconn.ReachAny},
		hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny},
		hostconn.Listener{Port: 8080, Reach: hostconn.ReachLoopback},
	)

	view, _ := bench.read(t, "")
	if kind, id := view.port(t, 3001); kind != "service" || id != dashboard {
		t.Errorf("3001 : %q %q, le service dashboard %s attendu", kind, id, dashboard)
	}
	if kind, _ := view.port(t, 9100); kind != "unexplained" {
		t.Errorf("9100 lancé à la main : %q, « non expliqué » attendu", kind)
	}
	if kind, _ := view.port(t, 8080); kind != "unexplained" {
		t.Errorf("8080 sur une machine distante : %q, ce n'est pas le port de l'interface", kind)
	}

	// Le service retiré, le même port n'est plus expliqué : l'explication se
	// calcule à la lecture, elle ne se garde pas.
	if err := bench.directory.DeleteService(context.Background(), dashboard); err != nil {
		t.Fatal(err)
	}
	view, _ = bench.read(t, "")
	if kind, _ := view.port(t, 3001); kind != "unexplained" {
		t.Errorf("3001 sans service : %q, « non expliqué » attendu", kind)
	}
}

func TestR_E2_1_TheInterfacePortOnTheServerMachineIsExplainedByTheProduct(t *testing.T) {
	// La machine de Kagu existe d'office ; son agent n'a pas à s'enrôler ici.
	bench := exposureBench{testServer: newTestServer(t), machineID: machine.LocalID}
	listening := []hostconn.Listener{
		{Port: 8080, Reach: hostconn.ReachLoopback},
		{Port: 8080, Reach: hostconn.ReachAny},
		{Port: 8081, Reach: hostconn.ReachLoopback},
	}
	if err := bench.hostConns.Record(context.Background(), machine.LocalID, hostconn.Report{Available: true, Listening: &listening}); err != nil {
		t.Fatal(err)
	}
	view, _ := bench.read(t, "")
	// Port et portée : 8080 sur toutes les adresses n'est pas l'interface,
	// qui écoute en boucle locale.
	if kind := view.portAt(t, 8080, "loopback"); kind != "product" {
		t.Errorf("8080 en boucle locale sur la machine de Kagu : %q, « product » attendu", kind)
	}
	if kind := view.portAt(t, 8080, "any"); kind != "unexplained" {
		t.Errorf("8080 sur toutes les adresses : %q, « non expliqué » attendu", kind)
	}
	if kind, _ := view.port(t, 8081); kind != "unexplained" {
		t.Errorf("8081 : %q", kind)
	}
}

// R-E2-2 : le verdict est « écoute », jamais « exposé » ; la portée est l'un de
// trois mots, et l'adresse d'écoute ne sort jamais.
func TestR_E2_2_TheVerdictIsListeningAndTheReachOneOfThree(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	bench.report(t,
		hostconn.Listener{Port: 22, Reach: hostconn.ReachAny},
		hostconn.Listener{Port: 5432, Reach: hostconn.ReachLoopback},
		hostconn.Listener{Port: 9000, Reach: hostconn.ReachAddress},
	)
	view, body := bench.read(t, "")
	reaches := map[string]bool{}
	for _, port := range view.Ports {
		if port.Verdict != "listening" {
			t.Errorf("port %d : verdict %q", port.Port, port.Verdict)
		}
		reaches[port.Reach] = true
	}
	if len(reaches) != 3 || !reaches["loopback"] || !reaches["any"] || !reaches["address"] {
		t.Errorf("portées : %v", reaches)
	}
	if strings.Contains(strings.ToLower(body), "expos") {
		t.Errorf("la réponse parle d'exposition : %s", body)
	}
}

// R-E2-3 : le nombre de relevés de suite qui portent un port ; un port qui
// disparaît repart de zéro (l'alerte à deux relevés : api_exposure_marks_test.go).
func TestR_E2_3_SeenCountCountsConsecutiveReportsAndAVanishedPortStartsOver(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	ssh := hostconn.Listener{Port: 22, Reach: hostconn.ReachAny}
	seen := func() int {
		t.Helper()
		view, _ := bench.read(t, "")
		for _, port := range view.Ports {
			if port.Port == 22 {
				return port.SeenCount
			}
		}
		return 0
	}

	bench.report(t, ssh)
	if got := seen(); got != 1 {
		t.Fatalf("après un relevé : %d, 1 attendu", got)
	}
	bench.report(t, ssh)
	if got := seen(); got != 2 {
		t.Fatalf("après deux relevés de suite : %d, 2 attendu", got)
	}
	bench.report(t)
	if got := seen(); got != 0 {
		t.Fatalf("le port a disparu : il ne doit plus être rendu (%d)", got)
	}
	bench.report(t, ssh)
	if got := seen(); got != 1 {
		t.Fatalf("revenu : %d, 1 attendu (il repart de zéro)", got)
	}
}

// R-E2-6 (E2 §6) : l'API dit si un relevé de ports a été reçu. Sans rapport, ou
// avec un rapport sans la clé, les ports sont « non observés » ; un relevé vide
// est observé (rien n'écoute) ; un rapport sans la clé n'efface pas le relevé
// d'avant sans le dire.
func TestR_E2_6_PortsObservedSaysWhetherAPortReportWasReceived(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	if view, _ := bench.read(t, ""); view.PortsObserved || len(view.Ports) != 0 {
		t.Fatalf("aucun rapport : %+v", view)
	}
	bench.reportWithoutPorts(t)
	if view, _ := bench.read(t, ""); view.PortsObserved {
		t.Fatal("un rapport sans la clé n'observe aucun port")
	}
	bench.report(t)
	if view, _ := bench.read(t, ""); !view.PortsObserved || len(view.Ports) != 0 {
		t.Fatalf("un relevé vide est observé, rien n'écoute : %+v", view)
	}
	bench.report(t, hostconn.Listener{Port: 22, Reach: hostconn.ReachAny})
	bench.reportWithoutPorts(t)
	view, _ := bench.read(t, "")
	if view.PortsObserved {
		t.Error("le dernier rapport ne portait pas les ports : non observés")
	}
	if len(view.Ports) != 1 || view.Ports[0].Port != 22 {
		t.Errorf("le relevé précédent ne s'efface pas : %+v", view.Ports)
	}
}

// R-E2-3 : un relevé que l'agent redit à la reconnexion (même date de lecture)
// ne compte pas deux fois ; une lecture neuve compte.
func TestR_E2_3_AReportRepeatedOnReconnectionIsNotCountedTwice(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	ssh := hostconn.Listener{Port: 22, Reach: hostconn.ReachAny}
	seen := func() int {
		t.Helper()
		view, _ := bench.read(t, "")
		return view.Ports[0].SeenCount
	}
	first := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	bench.reportRead(t, first, ssh)
	bench.reportRead(t, first, ssh)
	bench.reportRead(t, first, ssh)
	if got := seen(); got != 1 {
		t.Fatalf("le même relevé trois fois : %d, 1 attendu", got)
	}
	bench.reportRead(t, first.Add(time.Minute), ssh)
	if got := seen(); got != 2 {
		t.Fatalf("une lecture neuve : %d, 2 attendu", got)
	}
}

// R-E2-9 : un jeton en lecture lit la route ; une écriture lui reste fermée.
func TestR_E2_9_ATokenReadsTheExposureRoute(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	bench.report(t, hostconn.Listener{Port: 22, Reach: hostconn.ReachAny})
	bearer := bench.issueAPIToken(t, "lecteur")

	view, _ := bench.read(t, bearer)
	if len(view.Ports) != 1 || view.Ports[0].Port != 22 {
		t.Fatalf("le jeton lit : %+v", view.Ports)
	}
	if !tokenAccessOf(http.MethodGet, "/api/machines/{id}/exposure").isRead() {
		t.Error("la route n'est pas ouverte aux jetons")
	}
	// Une machine inconnue répond 404 au jeton comme à la personne.
	got := callBearerWith(bench.Server, http.MethodGet, "/api/machines/"+bastionID+"/exposure", bearer, "")
	if got.Code != http.StatusNotFound {
		t.Errorf("machine inconnue : %d", got.Code)
	}
	// Négatif : un jeton sans en-tête valide n'entre pas.
	anonymous := callBearerWith(bench.Server, http.MethodGet, "/api/machines/"+remoteID+"/exposure", "kgk_"+strings.Repeat("0", 40), "")
	if anonymous.Code != http.StatusUnauthorized {
		t.Errorf("jeton inconnu : %d", anonymous.Code)
	}
}

// R-E2-10 : le nom d'un compte et le commentaire d'une clé viennent de la
// machine : déclarés champs de tiers au registre (source host_name), la
// personne les lit tels quels, un jeton les reçoit marqués ; ports,
// protocoles, portées et empreintes restent.
func TestR_E2_10_ThirdPartyFieldsAreDeclaredAndNeverReachATokenUnmarked(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	bench.report(t, hostconn.Listener{Port: 22, Reach: hostconn.ReachAny, Account: witnessAccount})
	report := sshkeys.Report{Accounts: []sshkeys.Account{{Name: witnessAccount, UID: 1000, State: sshkeys.StateRead, Keys: []sshkeys.Key{
		sshKey("authorized_keys", sshKeyOne, "ssh-ed25519", 256, witnessComment),
	}}}}
	if got := bench.agentPost(bench.session, "/agent/signal", agentwire.SignalRequest{SSHKeys: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("signal : %d %s", got.Code, got.Body.String())
	}

	// Témoin : la personne lit les deux, sans marque.
	_, operatorBody := bench.read(t, "")
	for _, witness := range []string{witnessAccount, witnessComment} {
		if !strings.Contains(operatorBody, witness) {
			t.Fatalf("la personne ne lit pas %q : %s", witness, operatorBody)
		}
	}
	if strings.Contains(operatorBody, "untrusted") {
		t.Errorf("la personne ne reçoit aucune marque : %s", operatorBody)
	}

	path := "/api/machines/" + bench.machineID + "/exposure"
	got := callBearerWith(bench.Server, http.MethodGet, path, bench.issueAPIToken(t, "lecteur"), "")
	for _, witness := range []string{witnessAccount, witnessComment} {
		requireMarked(t, got, witness, untrusted.HostName)
	}
	var kept struct {
		SSH struct {
			Accounts []struct {
				Keys []struct {
					Fingerprint string `json:"fingerprint"`
				} `json:"keys"`
			} `json:"accounts"`
		} `json:"ssh"`
	}
	decodeAPI(t, got, &kept)
	if len(kept.SSH.Accounts) != 1 || len(kept.SSH.Accounts[0].Keys) != 1 || kept.SSH.Accounts[0].Keys[0].Fingerprint != sshKeyOne {
		t.Errorf("l'empreinte, valeur bornée, doit rester : %s", got.Body.String())
	}
}
