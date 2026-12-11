package proxyroute

import (
	"strings"
	"testing"
)

var allForms = []Form{TraefikFile, TraefikLabels, Nginx, Caddy}

// R-D5-20 : l'en-tête n'est écrit que pour une route qui le demande, dans
// chaque langue ; une route qui ne le demande pas n'en porte aucune trace.
func TestR_D5_20_OnlyAnAddressThatAsksCarriesTheRobotsHeader(t *testing.T) {
	asking := wiki
	asking.NoIndex = true
	for _, form := range allForms {
		t.Run(string(form), func(t *testing.T) {
			got, err := Render(asking, form)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(got, RobotsHeader) || !strings.Contains(got, RobotsValue) {
				t.Fatalf("the route does not carry the header:\n%s", got)
			}
			plain, err := Render(wiki, form)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(strings.ToLower(plain), "robots") || strings.Contains(plain, "noindex") {
				t.Fatalf("a route that does not ask carries the header:\n%s", plain)
			}
		})
	}
	if RobotsHeader != "X-Robots-Tag" || RobotsValue != "noindex, nofollow" {
		t.Fatalf("header %q: %q", RobotsHeader, RobotsValue)
	}
}

// R-D5-9 : le forwardAuth ne nomme que le point de vérification du SSO
// reconnu ; Route n'a aucun champ pour un secret. La valeur témoin est
// cherchée, geste entier, par TestR_D5_9_TheSSOSecretReachesNeitherTheRoute…
// (edge/server) et TestR_D5_9_AnSSOAddressRouteFileHoldsNoEnvValue
// (edge/agent).
func TestR_D5_9_TheForwardAuthNamesTheSSOAndHoldsNoSecret(t *testing.T) {
	guard, found := ForwardAuthOf("authelia", "authelia-app")
	if !found {
		t.Fatal("authelia is not a known SSO")
	}
	route := wiki
	route.ForwardAuth = &guard
	got, err := Render(route, TraefikFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"forwardAuth:", "authelia-app:9091/api/authz/forward-auth", "authResponseHeaders"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if _, found := ForwardAuthOf("unknown-sso", "x"); found {
		t.Error("a product Kagu cannot write was accepted")
	}
}

// R-D5-21 : le mot de passe demande basicAuth sur un fichier d'empreintes ;
// la route ne porte que le chemin de ce fichier.
func TestR_D5_21_TheRouteNamesTheUsersFileAndNeverAPassword(t *testing.T) {
	route := wiki
	route.BasicUser, route.UsersFile = "alice", "/etc/traefik/users/wiki.htpasswd"
	got, err := Render(route, TraefikFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"basicAuth:", "usersFile: \"/etc/traefik/users/wiki.htpasswd\"", "removeHeader: true"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "$2y$") {
		t.Errorf("a hash reached the route:\n%s", got)
	}
}
