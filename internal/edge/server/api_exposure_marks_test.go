package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// reportKeys envoie un relevé de clés SSH, comme l'agent le fait : un compte
// lucas qui porte ces empreintes.
func (b exposureBench) reportKeys(t *testing.T, fingerprints ...string) {
	t.Helper()
	keys := []sshkeys.Key{}
	for _, fingerprint := range fingerprints {
		keys = append(keys, sshKey("authorized_keys", fingerprint, "ssh-ed25519", 256, "clé "+fingerprint[len(fingerprint)-4:]))
	}
	report := sshkeys.Report{Accounts: []sshkeys.Account{{Name: "lucas", UID: 1000, State: sshkeys.StateRead, Keys: keys}}}
	if got := b.agentPost(b.session, "/agent/signal", agentwire.SignalRequest{SSHKeys: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("signal : %d %s", got.Code, got.Body.String())
	}
}

// openAlerts rend les alertes ouvertes de ce type.
func (b exposureBench) openAlerts(t *testing.T, kind alert.Kind) []alert.Alert {
	t.Helper()
	open, err := b.alerts.List(context.Background(), alert.StatusOpen)
	if err != nil {
		t.Fatal(err)
	}
	var found []alert.Alert
	for _, item := range open {
		if item.Kind == kind {
			found = append(found, item)
		}
	}
	return found
}

func (b exposureBench) expectPort(t *testing.T, port, protocol, note string) *httptest.ResponseRecorder {
	t.Helper()
	return callAPI(b.Server, http.MethodPut, "/api/machines/"+b.machineID+"/expected-ports/"+protocol+"/"+port, map[string]string{"note": note})
}

func keyRoute(fingerprint string) string {
	return "/api/ssh-keys/known/" + url.PathEscape(fingerprint)
}

// auditLines rend les lignes d'audit de cette action, de la plus récente à la plus ancienne.
func (b exposureBench) auditLines(t *testing.T, action audit.Action) []audit.Event {
	t.Helper()
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 100, ObjectKind: action.ObjectKind()})
	if err != nil {
		t.Fatal(err)
	}
	var found []audit.Event
	for _, event := range events {
		if event.Action == action {
			found = append(found, event)
		}
	}
	return found
}

// R-E2-3 : un port non expliqué vu deux relevés de suite ouvre l'alerte
// port_unexplained (faible gravité, une par machine, elle liste les ports) ; vu
// une fois, non. Marqué attendu, ou disparu, elle se ferme.
func TestR_E2_3_AnUnexplainedPortSeenTwiceInARowOpensTheAlertAndOnceDoesNot(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	hand := hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny}
	late := hostconn.Listener{Port: 9200, Reach: hostconn.ReachAny}

	bench.report(t, hand)
	if got := bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 0 {
		t.Fatalf("vu une fois : %+v", got)
	}
	bench.report(t, hand, late)
	got := bench.openAlerts(t, alert.KindPortUnexplained)
	if len(got) != 1 {
		t.Fatalf("vu deux fois de suite : %d alertes, une attendue", len(got))
	}
	if got[0].Severity != alert.SeverityAttention || got[0].MachineID != remoteID {
		t.Errorf("alerte : %+v", got[0])
	}
	if got[0].Details.Target != "9100/tcp" || got[0].Details.Count != 1 {
		t.Errorf("l'alerte liste le seul port vu deux fois : %+v", got[0].Details)
	}

	// Le second port atteint son deuxième relevé : la même alerte, deux ports.
	bench.report(t, hand, late)
	got = bench.openAlerts(t, alert.KindPortUnexplained)
	if len(got) != 1 || got[0].Details.Target != "9100/tcp, 9200/tcp" {
		t.Fatalf("une alerte par machine, qui liste les deux ports : %+v", got)
	}

	// Marquer attendu l'un laisse l'autre ; marquer le dernier ferme l'alerte.
	if put := bench.expectPort(t, "9100", "tcp", "exporter"); put.Code != http.StatusNoContent {
		t.Fatalf("marquer : %d %s", put.Code, put.Body.String())
	}
	if got = bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 1 || got[0].Details.Target != "9200/tcp" {
		t.Fatalf("après 9100 : %+v", got)
	}
	bench.report(t) // plus rien n'écoute : l'alerte se ferme au relevé
	if got = bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 0 {
		t.Fatalf("plus rien d'anormal : %+v", got)
	}
}

// R-E2-3 (suite) : un port revenu repart de un, et un port attendu, même vu
// plusieurs fois, ne réveille pas.
func TestR_E2_3_AnExpectedPortNeverOpensTheAlertAndAReturningPortStartsOver(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	port := hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny}
	if put := bench.expectPort(t, "9100", "tcp", ""); put.Code != http.StatusNoContent {
		t.Fatalf("marquer : %d", put.Code)
	}
	bench.report(t, port)
	bench.report(t, port)
	bench.report(t, port)
	if got := bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 0 {
		t.Fatalf("port attendu : %+v", got)
	}
	view, _ := bench.read(t, "")
	if kind, _ := view.port(t, 9100); kind != "expected" {
		t.Errorf("expliqué par %q, « expected » attendu", kind)
	}

	// Le même numéro en UDP n'est pas celui qui est attendu.
	udp := hostconn.Listener{Port: 9100, Protocol: hostconn.ProtocolUDP, Reach: hostconn.ReachAny}
	bench.report(t, udp)
	bench.report(t, udp)
	if got := bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 1 || got[0].Details.Target != "9100/udp" {
		t.Fatalf("9100/udp n'est pas attendu : %+v", got)
	}
	// Le retirer de la liste le remet parmi ce qu'on signale.
	if del := callAPI(bench.Server, http.MethodDelete, "/api/machines/"+remoteID+"/expected-ports/tcp/9100", nil); del.Code != http.StatusNoContent {
		t.Fatalf("retirer : %d %s", del.Code, del.Body.String())
	}
	bench.report(t, port)
	bench.report(t, port)
	if got := bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 1 || got[0].Details.Target != "9100/tcp" {
		t.Fatalf("après retrait : %+v", got)
	}
}

// R-E2-4 : une clé est reconnue quand son empreinte est dans la liste, sur toutes
// les machines ; une autre ouvre ssh_key_unknown, en danger (Q-T10-10-1) ; la
// liste retirée, l'alerte se rouvre.
func TestR_E2_4_ARecognizedKeyRaisesNoAlertAnotherOpensItInDangerAndForgettingReopensIt(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	if put := callAPI(bench.Server, http.MethodPut, keyRoute(sshKeyOne), map[string]string{"label": "portable de Lucas"}); put.Code != http.StatusNoContent {
		t.Fatalf("reconnaître : %d %s", put.Code, put.Body.String())
	}
	bench.reportKeys(t, sshKeyOne)
	if got := bench.openAlerts(t, alert.KindSSHKeyUnknown); len(got) != 0 {
		t.Fatalf("clé reconnue : %+v", got)
	}

	bench.reportKeys(t, sshKeyOne, sshKeyTwo)
	got := bench.openAlerts(t, alert.KindSSHKeyUnknown)
	if len(got) != 1 {
		t.Fatalf("une clé inconnue : %d alertes", len(got))
	}
	if got[0].Severity != alert.SeverityDanger {
		t.Errorf("gravité %q : ssh_key_unknown est en danger (Q-T10-10-1)", got[0].Severity)
	}
	if got[0].Details.Target != sshKeyTwo || got[0].Details.Count != 1 {
		t.Errorf("l'alerte nomme la seule clé inconnue : %+v", got[0].Details)
	}

	// La reconnaître ferme l'alerte, la retirer de la liste la rouvre.
	if put := callAPI(bench.Server, http.MethodPut, keyRoute(sshKeyTwo), map[string]string{"label": "vieux pc"}); put.Code != http.StatusNoContent {
		t.Fatalf("reconnaître la seconde : %d", put.Code)
	}
	if got = bench.openAlerts(t, alert.KindSSHKeyUnknown); len(got) != 0 {
		t.Fatalf("toutes reconnues : %+v", got)
	}
	if del := callAPI(bench.Server, http.MethodDelete, keyRoute(sshKeyOne), nil); del.Code != http.StatusNoContent {
		t.Fatalf("retirer de la liste : %d %s", del.Code, del.Body.String())
	}
	got = bench.openAlerts(t, alert.KindSSHKeyUnknown)
	if len(got) != 1 || got[0].Details.Target != sshKeyOne || got[0].Severity != alert.SeverityDanger {
		t.Fatalf("la clé retirée de la liste rouvre l'alerte : %+v", got)
	}
}

// La liste vaut sur toutes les machines : la clé reconnue ne réveille personne.
func TestR_E2_4_TheListHoldsOnEveryMachine(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	other, _ := bench.enroll(t, "bastion", bastionID)
	session, err := bench.machines.Connect(context.Background(), other, "192.0.2.2", "v0.0.1", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if put := callAPI(bench.Server, http.MethodPut, keyRoute(sshKeyOne), map[string]string{"label": "portable"}); put.Code != http.StatusNoContent {
		t.Fatalf("reconnaître : %d", put.Code)
	}
	bastion := exposureBench{testServer: bench.testServer, machineID: bastionID, session: session.Token}
	bench.reportKeys(t, sshKeyOne)
	bastion.reportKeys(t, sshKeyOne)
	if got := bench.openAlerts(t, alert.KindSSHKeyUnknown); len(got) != 0 {
		t.Fatalf("clé reconnue sur deux machines : %+v", got)
	}
	// La retirer rouvre l'alerte sur chaque machine qui la porte.
	if del := callAPI(bench.Server, http.MethodDelete, keyRoute(sshKeyOne), nil); del.Code != http.StatusNoContent {
		t.Fatalf("retirer : %d", del.Code)
	}
	machines := []string{}
	for _, item := range bench.openAlerts(t, alert.KindSSHKeyUnknown) {
		machines = append(machines, item.MachineID)
	}
	slices.Sort(machines)
	if want := []string{remoteID, bastionID}; !slices.Equal(machines, want) && !slices.Equal(machines, []string{bastionID, remoteID}) {
		t.Fatalf("alertes sur %v, %v attendues", machines, want)
	}
}

// « Tout marquer attendu » : chaque port non expliqué et chaque clé inconnue
// de la machine, une ligne d'audit par élément.
func TestR_E2_4_AcceptAllWritesOneAuditLinePerElement(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	explained := hostconn.Listener{Port: 9300, Reach: hostconn.ReachAny}
	bench.report(t, hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny}, hostconn.Listener{Port: 9200, Protocol: hostconn.ProtocolUDP, Reach: hostconn.ReachAny}, explained)
	if put := bench.expectPort(t, "9300", "tcp", "déjà dit"); put.Code != http.StatusNoContent {
		t.Fatalf("marquer : %d", put.Code)
	}
	bench.reportKeys(t, sshKeyOne, sshKeyTwo)
	if got := bench.openAlerts(t, alert.KindSSHKeyUnknown); len(got) != 1 {
		t.Fatalf("avant : %+v", got)
	}

	before := len(bench.auditLines(t, audit.ExpectedPortCreate))
	got := callAPI(bench.Server, http.MethodPost, "/api/machines/"+remoteID+"/exposure/accept-all", map[string]any{
		"note": "premier passage", "ports": []string{"9100/tcp", "9200/udp"}, "fingerprints": []string{sshKeyOne, sshKeyTwo},
	})
	if got.Code != http.StatusOK {
		t.Fatalf("tout marquer : %d %s", got.Code, got.Body.String())
	}
	var response struct{ Ports, Keys int }
	decodeAPI(t, got, &response)
	if response.Ports != 2 || response.Keys != 2 {
		t.Fatalf("réponse : %+v, deux ports et deux clés attendus", response)
	}
	if lines := bench.auditLines(t, audit.ExpectedPortCreate); len(lines)-before != 2 {
		t.Errorf("%d lignes d'audit pour deux ports", len(lines)-before)
	}
	keyLines := bench.auditLines(t, audit.KnownSSHKeyCreate)
	if len(keyLines) != 2 {
		t.Fatalf("%d lignes d'audit pour deux clés", len(keyLines))
	}
	for _, line := range keyLines {
		if line.ObjectName != "premier passage" || !sshkeys.IsFingerprint(line.ObjectID) {
			t.Errorf("ligne d'audit d'une clé : %+v", line)
		}
	}
	for _, kind := range []alert.Kind{alert.KindPortUnexplained, alert.KindSSHKeyUnknown} {
		if open := bench.openAlerts(t, kind); len(open) != 0 {
			t.Errorf("%s encore ouverte : %+v", kind, open)
		}
	}
	// Rien à marquer : zéro, et aucune ligne de plus.
	again := callAPI(bench.Server, http.MethodPost, "/api/machines/"+remoteID+"/exposure/accept-all", map[string]string{})
	decodeAPI(t, again, &response)
	if again.Code != http.StatusOK || response.Ports != 0 || response.Keys != 0 || len(bench.auditLines(t, audit.KnownSSHKeyCreate)) != 2 {
		t.Errorf("second passage : %d %+v", again.Code, response)
	}
}

// L'écran a montré une liste ; ce qui est apparu depuis reste signalé, et ce
// qu'il nomme sans que le relevé le porte est refusé sans rien écrire.
func TestR_E2_4_AcceptAllMarksOnlyWhatTheScreenShowed(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	accept := func(body map[string]any) *httptest.ResponseRecorder {
		return callAPI(bench.Server, http.MethodPost, "/api/machines/"+remoteID+"/exposure/accept-all", body)
	}
	written := func() int {
		return len(bench.auditLines(t, audit.ExpectedPortCreate)) + len(bench.auditLines(t, audit.KnownSSHKeyCreate))
	}
	bench.report(t, hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny}, hostconn.Listener{Port: 9200, Reach: hostconn.ReachAny})
	bench.reportKeys(t, sshKeyOne, sshKeyTwo)

	refused := map[string]struct {
		body map[string]any
		key  string
	}{
		"port absent du relevé": {map[string]any{"ports": []string{"9100/tcp", "9999/tcp"}}, "exposure.not_reported"},
		"clé absente du relevé": {map[string]any{"fingerprints": []string{sshKeyOne, "SHA256:" + strings.Repeat("Z", 43)}}, "exposure.not_reported"},
		"port mal écrit":        {map[string]any{"ports": []string{"9100"}}, "exposure.port_invalid"},
		"empreinte mal écrite":  {map[string]any{"fingerprints": []string{"nope"}}, "exposure.fingerprint_invalid"},
		"note trop longue":      {map[string]any{"note": strings.Repeat("n", 201), "ports": []string{"9100/tcp"}}, "exposure.note_invalid"},
		"nom de clé trop long":  {map[string]any{"note": strings.Repeat("n", 81), "ports": []string{"9100/tcp"}, "fingerprints": []string{sshKeyOne}}, "exposure.label_invalid"},
	}
	for name, test := range refused {
		got := accept(test.body)
		if got.Code != http.StatusUnprocessableEntity || !strings.Contains(got.Body.String(), test.key) || written() != 0 {
			t.Errorf("%s : %d %s, %d écritures", name, got.Code, got.Body.String(), written())
		}
	}

	// Un port et une clé apparaissent après l'affichage ; le clic ne les couvre pas.
	bench.report(t, hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny}, hostconn.Listener{Port: 9200, Reach: hostconn.ReachAny}, hostconn.Listener{Port: 9300, Reach: hostconn.ReachAny})
	bench.reportKeys(t, sshKeyOne, sshKeyTwo)
	got := accept(map[string]any{"ports": []string{"9100/tcp"}, "fingerprints": []string{sshKeyOne}})
	var response struct{ Ports, Keys int }
	decodeAPI(t, got, &response)
	if got.Code != http.StatusOK || response.Ports != 1 || response.Keys != 1 {
		t.Fatalf("tout marquer : %d %s", got.Code, got.Body.String())
	}
	ports := bench.auditLines(t, audit.ExpectedPortCreate)
	keys := bench.auditLines(t, audit.KnownSSHKeyCreate)
	if len(ports) != 1 || ports[0].ObjectName != "9100/tcp" || len(keys) != 1 || keys[0].ObjectID != sshKeyOne {
		t.Errorf("marqué : %+v %+v", ports, keys)
	}
	if open := bench.openAlerts(t, alert.KindSSHKeyUnknown); len(open) != 1 {
		t.Errorf("la clé non listée doit rester signalée : %+v", open)
	}
}

// Marquer, reconnaître et retirer laissent chacun leur ligne d'audit, sous le
// nom de la personne.
func TestR_E2_4_EveryGestureIsAudited(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	bench.expectPort(t, "9100", "tcp", "exporter")
	callAPI(bench.Server, http.MethodDelete, "/api/machines/"+remoteID+"/expected-ports/tcp/9100", nil)
	callAPI(bench.Server, http.MethodPut, keyRoute(sshKeyOne), map[string]string{"label": "portable"})
	callAPI(bench.Server, http.MethodDelete, keyRoute(sshKeyOne), nil)
	for _, action := range []audit.Action{audit.ExpectedPortCreate, audit.ExpectedPortDelete, audit.KnownSSHKeyCreate, audit.KnownSSHKeyDelete} {
		lines := bench.auditLines(t, action)
		if len(lines) != 1 || lines[0].Actor.Kind != audit.ActorOperator {
			t.Errorf("%s : %+v", action, lines)
		}
	}
	if lines := bench.auditLines(t, audit.ExpectedPortCreate); lines[0].ObjectName != "9100/tcp" || lines[0].Details["note"] != "exporter" || lines[0].ObjectID != remoteID {
		t.Errorf("ligne du port : %+v", lines[0])
	}
}

// Négatifs : ce que le serveur refuse, et ce qu'il n'écrit pas alors.
func TestR_E2_4_RefusesWhatIsNotAPortAFingerprintOrAName(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	cases := map[string]struct {
		method, path string
		body         any
		status       int
		key          string
	}{
		"port hors bornes":       {http.MethodPut, "/api/machines/" + remoteID + "/expected-ports/tcp/70000", map[string]string{"note": ""}, http.StatusUnprocessableEntity, "exposure.port_invalid"},
		"port nul":               {http.MethodPut, "/api/machines/" + remoteID + "/expected-ports/tcp/0", map[string]string{"note": ""}, http.StatusUnprocessableEntity, "exposure.port_invalid"},
		"port pas un nombre":     {http.MethodPut, "/api/machines/" + remoteID + "/expected-ports/tcp/ssh", map[string]string{"note": ""}, http.StatusUnprocessableEntity, "exposure.port_invalid"},
		"protocole inconnu":      {http.MethodPut, "/api/machines/" + remoteID + "/expected-ports/sctp/22", map[string]string{"note": ""}, http.StatusUnprocessableEntity, "exposure.port_invalid"},
		"note trop longue":       {http.MethodPut, "/api/machines/" + remoteID + "/expected-ports/tcp/22", map[string]string{"note": strings.Repeat("x", 201)}, http.StatusUnprocessableEntity, "exposure.note_invalid"},
		"note à caractère ctrl":  {http.MethodPut, "/api/machines/" + remoteID + "/expected-ports/tcp/22", map[string]string{"note": "a\x1b[31mb"}, http.StatusUnprocessableEntity, "exposure.note_invalid"},
		"machine inconnue":       {http.MethodPut, "/api/machines/" + bastionID + "/expected-ports/tcp/22", map[string]string{"note": ""}, http.StatusNotFound, ""},
		"empreinte mal formée":   {http.MethodPut, "/api/ssh-keys/known/SHA256:court", map[string]string{"label": "x"}, http.StatusUnprocessableEntity, "exposure.fingerprint_invalid"},
		"nom vide":               {http.MethodPut, keyRoute(sshKeyOne), map[string]string{"label": "  "}, http.StatusUnprocessableEntity, "exposure.label_invalid"},
		"nom trop long":          {http.MethodPut, keyRoute(sshKeyOne), map[string]string{"label": strings.Repeat("x", 81)}, http.StatusUnprocessableEntity, "exposure.label_invalid"},
		"corps inconnu":          {http.MethodPut, keyRoute(sshKeyOne), map[string]string{"nom": "x"}, http.StatusBadRequest, ""},
		"port jamais attendu":    {http.MethodDelete, "/api/machines/" + remoteID + "/expected-ports/tcp/22", nil, http.StatusNotFound, ""},
		"clé jamais reconnue":    {http.MethodDelete, keyRoute(sshKeyOne), nil, http.StatusNotFound, ""},
		"tout marquer, inconnue": {http.MethodPost, "/api/machines/" + bastionID + "/exposure/accept-all", map[string]string{}, http.StatusNotFound, ""},
	}
	for name, test := range cases {
		got := callAPI(bench.Server, test.method, test.path, test.body)
		if got.Code != test.status {
			t.Errorf("%s : %d %s, %d attendu", name, got.Code, got.Body.String(), test.status)
			continue
		}
		if test.key != "" && errorCode(t, got) != test.key {
			t.Errorf("%s : clé %q, %q attendue", name, errorCode(t, got), test.key)
		}
	}
	for _, action := range []audit.Action{audit.ExpectedPortCreate, audit.KnownSSHKeyCreate} {
		if lines := bench.auditLines(t, action); len(lines) != 0 {
			t.Errorf("un refus a laissé une ligne d'audit : %+v", lines)
		}
	}
}

// R-E2-5 : « Marquer attendu » et « Reconnaître » sont de niveau 3 : interface
// seulement. Un jeton qui porte tous les verbes reçoit 403 sur les cinq routes,
// aucun verbe ouvert aux jetons ne les a, et apply refuse un fichier qui porte
// expected_ports ou known_ssh_keys.
func TestR_E2_5_ATokenWithEveryVerbIsRefusedOnTheFiveRoutesAndWritesNothing(t *testing.T) {
	bench := newExposureBench(t, remoteID)
	bench.report(t, hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny})
	bench.report(t, hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny})
	bench.reportKeys(t, sshKeyOne)
	bearer := bench.issueEveryVerbToken(t, "tous les verbes")
	machinePath := "/api/machines/" + remoteID

	routes := []struct{ method, path, pattern, body string }{
		{http.MethodPut, machinePath + "/expected-ports/tcp/9100", "/api/machines/{id}/expected-ports/{proto}/{port}", `{"note":"ok"}`},
		{http.MethodDelete, machinePath + "/expected-ports/tcp/9100", "/api/machines/{id}/expected-ports/{proto}/{port}", ``},
		{http.MethodPost, machinePath + "/exposure/accept-all", "/api/machines/{id}/exposure/accept-all", `{}`},
		{http.MethodPut, keyRoute(sshKeyOne), "/api/ssh-keys/known/{fingerprint}", `{"label":"agent"}`},
		{http.MethodDelete, keyRoute(sshKeyOne), "/api/ssh-keys/known/{fingerprint}", ``},
	}
	for _, route := range routes {
		if got := callBearerBody(bench.Server, route.method, route.path, bearer, route.body); got.Code != http.StatusForbidden {
			t.Errorf("%s %s : %d, 403 attendu", route.method, route.path, got.Code)
		}
		if access := tokenAccessOf(route.method, route.pattern); access.isRead() || access.isVerb() {
			t.Errorf("%s %s : un jeton y a accès (%+v)", route.method, route.pattern, access)
		}
		for _, offered := range verb.Default.OpenToTokens() {
			for _, form := range offered.Routes() {
				if form.Route == route.method+" "+route.pattern {
					t.Errorf("le verbe %s ouvert aux jetons a la route %s %s", offered.ID, route.method, route.pattern)
				}
			}
		}
	}
	// Le refus n'a rien écrit : le port reste à signaler, la clé inconnue.
	if got := bench.openAlerts(t, alert.KindPortUnexplained); len(got) != 1 {
		t.Errorf("le port n'est plus signalé : %+v", got)
	}
	if got := bench.openAlerts(t, alert.KindSSHKeyUnknown); len(got) != 1 {
		t.Errorf("la clé n'est plus inconnue : %+v", got)
	}
	for _, action := range []audit.Action{audit.ExpectedPortCreate, audit.ExpectedPortDelete, audit.KnownSSHKeyCreate, audit.KnownSSHKeyDelete} {
		if lines := bench.auditLines(t, action); len(lines) != 0 {
			t.Errorf("%s : le refus a laissé %+v", action, lines)
		}
	}
	// La lecture, elle, reste ouverte : un agent dit « le port 9100 écoute ».
	if got := callBearerWith(bench.Server, http.MethodGet, machinePath+"/exposure", bearer, ""); got.Code != http.StatusOK {
		t.Errorf("lecture : %d", got.Code)
	}
}

// Les quatre gestes sont au registre au niveau 3, fermés aux jetons, avec leur
// raison ; « Tout marquer attendu » est du même niveau.
func TestR_E2_5_TheGesturesAreLevelThreeInTheRegistryAndNoTokenVerbHasThem(t *testing.T) {
	for _, id := range []string{"exposure.port.expect", "exposure.port.unexpect", "exposure.key.recognise", "exposure.key.unrecognise", "exposure.accept_all"} {
		offered, found := verb.Default.Lookup(id)
		if !found {
			t.Errorf("%s : absent du registre", id)
			continue
		}
		if offered.Level != 3 || offered.Token || offered.Reason != "api_token.verb_exposure_reason" {
			t.Errorf("%s : niveau %d, jeton %v, raison %q", id, offered.Level, offered.Token, offered.Reason)
		}
	}
	for _, offered := range verb.Default.OpenToTokens() {
		if strings.HasPrefix(offered.ID, "exposure.") {
			t.Errorf("%s est ouvert aux jetons", offered.ID)
		}
	}
	if _, _, err := newTestServer(t).apiTokens.Create(context.Background(), apitoken.Request{Client: "test", Name: "essai", Scope: apitoken.ScopeWrite, Verbs: []string{"exposure.port.expect"}}); err == nil {
		t.Error("un jeton a reçu exposure.port.expect")
	}
}

// apply refuse un fichier qui porte les deux listes : un fichier venu d'un tiers
// ne peut pas glisser une clé reconnue (E2 §7).
func TestR_E2_5_ApplyRefusesAFileWithExpectedPortsOrKnownSSHKeys(t *testing.T) {
	for _, key := range []string{"expected_ports", "known_ssh_keys"} {
		file := "version: 1\n" + key + ":\n  - machine: vps\n    port: 22\n"
		_, problems := manifest.Parse([]byte(file))
		if len(problems) == 0 || problems[0].Key != manifest.KeyUnknownKey || problems[0].Value != key {
			t.Errorf("%s : %+v, clé inconnue attendue", key, problems)
		}
		server := newTestServer(t)
		for _, route := range []string{"/api/manifest/plan", "/api/manifest/apply"} {
			got := callAPI(server.Server, http.MethodPost, route, manifestPayload(file, false, ""))
			var reply struct {
				Applicable bool `json:"applicable"`
			}
			if got.Code == http.StatusNoContent || (got.Code == http.StatusOK && (json.Unmarshal(got.Body.Bytes(), &reply) != nil || reply.Applicable)) {
				t.Errorf("%s avec %s : %d %s", route, key, got.Code, got.Body.String())
			}
		}
		if known, err := server.exposure.Recognized(context.Background()); err != nil || len(known) != 0 {
			t.Errorf("apply a écrit des clés reconnues : %v %v", known, err)
		}
	}
}
