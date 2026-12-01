package tlsinspect

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sync/atomic"
	"testing"
)

// R-D5-11 : le droit au réseau privé devient un paramètre d'Inspect.
// Le verdict d'une adresse l'appelle sans ce droit : sinon un jeton ferait
// sonder 127.0.0.1 par un nom à lui (R-D5-11).

// inspectWithRight appelle Inspect avec ou sans le droit au réseau privé.
func inspectWithRight(t *testing.T, rawURL string, allowPrivate bool) Report {
	t.Helper()
	report, err := Inspect(context.Background(), rawURL, allowPrivate)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// countingTLSServer compte les connexions TCP reçues : « aucune connexion »
// se mesure ici, pas seulement au rapport rendu.
func countingTLSServer(t *testing.T) (server *httptest.Server, connections *atomic.Int32) {
	t.Helper()
	connections = &atomic.Int32{}
	server = httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, connections
}

// Sans le droit, une adresse de la boucle locale n'est pas jointe : aucune
// connexion, et la cause est « interdite ». Avec le droit (l'agent et la
// saisie de l'opérateur), elle l'est.
func TestR_D5_11_InspectWithoutThePrivateRightNeverReachesTheLoopback(t *testing.T) {
	server, connections := countingTLSServer(t)

	refused := inspectWithRight(t, server.URL, false)
	if refused.Outcome != Unreachable || refused.Cause != CauseForbidden {
		t.Errorf("sans le droit : %+v, injoignable et interdite attendus", refused)
	}
	if refused.Fingerprint != "" {
		t.Error("une adresse non jointe ne donne pas d'empreinte")
	}
	if got := connections.Load(); got != 0 {
		t.Errorf("%d connexion(s) reçue(s) sans le droit au réseau privé", got)
	}

	joined := inspectWithRight(t, server.URL, true)
	if joined.Outcome == Unreachable {
		t.Errorf("avec le droit : %+v, la boucle locale doit être jointe", joined)
	}
	if connections.Load() == 0 {
		t.Error("avec le droit, le serveur n'a reçu aucune connexion : le témoin ne prouve rien")
	}
}

// Une logique, une définition : le droit ne se redit pas en dur dans Inspect.
func TestR_D5_11_InspectDoesNotHardCodeThePrivateRight(t *testing.T) {
	source, err := os.ReadFile("inspect.go")
	if err != nil {
		t.Fatal(err)
	}
	if hardCoded := regexp.MustCompile(`DialWith\([^\n]*,\s*true\)`); hardCoded.Match(source) {
		t.Error("inspect.go appelle DialWith(…, true) en dur : le droit au réseau privé est un paramètre d'Inspect")
	}
}
