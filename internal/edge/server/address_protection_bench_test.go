package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/proxyroute"
	"github.com/ldesfontaine/kagu/internal/kit/htpasswd"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le banc de l'adresse protégée (T07-09) : la route que l'agent écrit
// (agentwire.RenderRoute) et le fichier d'utilisateurs qu'il pose à côté
// (htpasswd.Write, l'écriture de settleUsers), servis par le Traefik épinglé
// du banc (v3.5.3, BENCH_TRAEFIK_IMAGE du Makefile). Il éprouve sur cette
// version les clés headers.customResponseHeaders, basicAuth.usersFile et
// removeHeader, et l'empreinte $2y$ ; les limites du banc Traefik valent ici.

const (
	benchPreprodID = "svc_00000000000000c1"
	benchProdID    = "svc_00000000000000c2"
	benchUser      = "client"
	benchPassword  = "temoin-banc-mot-de-passe-5e2d" // gitleaks:allow
)

// writeBenchRoute dépose la route du service dans le dossier du banc.
func writeBenchRoute(t *testing.T, routes, serviceID string, addresses []agentwire.RouteAddress) string {
	t.Helper()
	route, err := agentwire.RenderRoute(serviceID, addresses)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("route de %s :\n%s", serviceID, route)
	if err := os.WriteFile(filepath.Join(routes, agentwire.RouteFileName(serviceID)), []byte(route), 0o644); err != nil {
		t.Fatal(err)
	}
	return route
}

// R-D5-20, `curl -sI` : la préproduction (« Ne pas indexer » cochée d'office
// hors du principal) répond X-Robots-Tag: noindex, nofollow ; la production
// ne répond aucun X-Robots-Tag.
func TestR_D5_20_TraefikAnswersTheRobotsHeaderOnPreprodAndNothingOnProd(t *testing.T) {
	routes, ask := startTraefikBench(t)
	writeBenchRoute(t, routes, benchPreprodID, []agentwire.RouteAddress{{Host: "pp.example.org", Path: "/", Unit: "wiki-app", Port: 8080, NoIndex: true}})
	writeBenchRoute(t, routes, benchProdID, []agentwire.RouteAddress{{Host: "www.example.org", Path: "/", Unit: "wiki-app", Port: 8080}})

	preprod := ask("pp.example.org", http.StatusOK, traefikLogin{})
	if got := preprod.Header.Values(proxyroute.RobotsHeader); len(got) != 1 || got[0] != "noindex, nofollow" {
		t.Fatalf("préproduction : %s %q, « noindex, nofollow » attendu", proxyroute.RobotsHeader, got)
	}
	prod := ask("www.example.org", http.StatusOK, traefikLogin{})
	if got := prod.Header.Values(proxyroute.RobotsHeader); len(got) != 0 {
		t.Fatalf("production : %s %q, aucun attendu", proxyroute.RobotsHeader, got)
	}
}

// R-D5-21 : sans identifiants, ou avec un mauvais mot de passe, Traefik
// répond 401 ; le bon passe, et le service ne reçoit pas l'en-tête des
// identifiants (removeHeader). Le fichier d'utilisateurs est en 0600, la
// route ne porte que son chemin, jamais le mot de passe ni l'empreinte.
func TestR_D5_21_TraefikAnswers401WithoutCredentials(t *testing.T) {
	routes, ask := startTraefikBench(t)
	hash, err := htpasswd.HashPassword([]byte(benchPassword))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(routes)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := htpasswd.Write(root, agentwire.UsersFileName(benchPreprodID), []htpasswd.Entry{{User: benchUser, Hash: hash}}); err != nil {
		t.Fatal(err)
	}
	route := writeBenchRoute(t, routes, benchPreprodID, []agentwire.RouteAddress{
		{Host: "pp.example.org", Path: "/", Unit: "wiki-app", Port: 8080, NoIndex: true, BasicUser: benchUser},
	})
	if strings.Contains(route, benchPassword) || strings.Contains(route, hash) {
		t.Fatalf("la route porte le mot de passe ou son empreinte :\n%s", route)
	}

	refused := ask("pp.example.org", http.StatusUnauthorized, traefikLogin{})
	if refused.Code != http.StatusUnauthorized || strings.Contains(refused.Body, "Hostname") {
		t.Fatalf("sans identifiants : %d %q, 401 attendu", refused.Code, refused.Body)
	}
	if got := refused.Header.Get(proxyroute.RobotsHeader); got != proxyroute.RobotsValue {
		t.Errorf("le 401 ne porte pas l'en-tête : %q", got)
	}
	if wrong := ask("pp.example.org", 0, traefikLogin{User: benchUser, Password: benchPassword + "-faux"}); wrong.Code != http.StatusUnauthorized {
		t.Fatalf("mauvais mot de passe : %d, 401 attendu", wrong.Code)
	}
	if other := ask("pp.example.org", 0, traefikLogin{User: "relecteur", Password: benchPassword}); other.Code != http.StatusUnauthorized {
		t.Fatalf("utilisateur inconnu : %d, 401 attendu", other.Code)
	}
	served := ask("pp.example.org", http.StatusOK, traefikLogin{User: benchUser, Password: benchPassword})
	if !strings.Contains(served.Body, "Hostname") {
		t.Fatalf("avec le mot de passe : %d %q, 200 du service attendu", served.Code, served.Body)
	}
	if strings.Contains(served.Body, "Authorization") {
		t.Errorf("le service a reçu les identifiants :\n%s", served.Body)
	}
}
