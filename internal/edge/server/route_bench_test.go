package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le banc de la route d'un service (T07-07, D5 §8) : « un service avec une
// adresse répond en HTTPS sans geste sur le proxy ». Le Traefik du banc tourne
// déjà ; la route que l'agent écrit (agentwire.RenderRoute, comparée octet
// pour octet à celle du serveur) est déposée sous son nom, svc-<id>.yml, dans
// le dossier qu'il relit : le nom répond, sans rechargement ni retouche. Les
// limites du banc Traefik valent ici (certificat par défaut, pas de Let's
// Encrypt) ; le réseau par service (T07-08) est remplacé par le réseau du banc.
func TestR_D5_5_AServiceRouteIsServedInHTTPSWithoutTouchingTheProxy(t *testing.T) {
	routes, ask := startTraefikBench(t)
	if before := ask("wiki.example.org", 0, traefikLogin{}); before.Code != http.StatusNotFound {
		t.Fatalf("avant la route : %d, 404 attendu", before.Code)
	}
	const serviceID = "svc_00000000000000b1"
	route, err := agentwire.RenderRoute(serviceID, []agentwire.RouteAddress{
		{Host: "wiki.example.org", Path: "/", Unit: "wiki-app", Port: 8080},
		{Host: "docs.example.org", Path: "/guide", Unit: "wiki-app", Port: 8080},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("route du service :\n%s", route)
	if err := os.WriteFile(filepath.Join(routes, agentwire.RouteFileName(serviceID)), []byte(route), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"wiki.example.org", "docs.example.org/guide"} {
		answer := ask(host, http.StatusOK, traefikLogin{})
		if answer.Code != http.StatusOK || !strings.Contains(answer.Body, "Hostname") {
			t.Fatalf("%s : %d %q, 200 du service attendu", host, answer.Code, answer.Body)
		}
	}
	// La route retirée (retrait du service, version sans adresse) : le nom ne
	// répond plus.
	if err := os.Remove(filepath.Join(routes, agentwire.RouteFileName(serviceID))); err != nil {
		t.Fatal(err)
	}
	ask("wiki.example.org", http.StatusNotFound, traefikLogin{})
	ask("docs.example.org/guide", http.StatusNotFound, traefikLogin{})
}
