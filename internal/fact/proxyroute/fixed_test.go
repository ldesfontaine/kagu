package proxyroute

import (
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// T07-11 : la route fixe vers serve (R-ADR-5, R-D5-9, R-D5-16, R-D5-17).

var fixedSSO = FixedSSO{
	ForwardAuth:  "http://authelia:9091/api/authz/forward-auth",
	SecretHeader: "X-Product-Proxy-Secret",
	SecretValue:  "{{product:PRODUCT_FORWARD_SECRET}}",
	OpenPaths:    []string{"/agent/", "/ping/", "/statut", "/releases/", "/assets/", "/theme.js", "/favicon.svg"},
}

func fixedRoute(sso *FixedSSO) FixedRoute {
	return FixedRoute{Name: "product", Hosts: []string{"admin.example.org"}, Target: "http://host.docker.internal:8080", SSO: sso}
}

// fixedRouters lit les routeurs d'une route fixe rendue.
func fixedRouters(t *testing.T, text string) map[string]map[string]any {
	t.Helper()
	var parsed struct {
		HTTP struct {
			Routers map[string]map[string]any `yaml:"routers"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, text)
	}
	return parsed.HTTP.Routers
}

func mustFixed(t *testing.T, route FixedRoute) string {
	t.Helper()
	text, err := FixedRoutesFileOf(route)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestFixedRoutesFileOf_IsItsGolden(t *testing.T) {
	for file, sso := range map[string]*FixedSSO{"fixed.golden.yml": nil, "fixed_sso.golden.yml": &fixedSSO} {
		if got, want := mustFixed(t, fixedRoute(sso)), golden(t, file); got != want {
			t.Errorf("%s :\n%s\nattendu :\n%s", file, got, want)
		}
	}
}

// R-D5-17 : chaque réponse de l'interface reçoit HSTS un an et COOP, avec ou
// sans SSO, chemins ouverts compris.
func TestR_D5_17_TheFixedRouteSetsHSTSAndCOOPOnEveryRouter(t *testing.T) {
	for _, sso := range []*FixedSSO{nil, &fixedSSO} {
		text := mustFixed(t, fixedRoute(sso))
		if !strings.Contains(text, "stsSeconds: 31536000\n") || !strings.Contains(text, `Cross-Origin-Opener-Policy: "same-origin"`) {
			t.Fatalf("headers missing:\n%s", text)
		}
		for name, router := range fixedRouters(t, text) {
			middlewares, _ := router["middlewares"].([]any)
			if len(middlewares) == 0 || middlewares[len(middlewares)-1] != "product-headers" {
				t.Errorf("router %s does not end with the headers: %v", name, middlewares)
			}
		}
	}
}

// R-D5-16 : chaque routeur de la route fixe a la priorité la plus haute ;
// en SSO, la règle de l'interface est la négation exacte de celle des
// chemins ouverts (aucune requête ne satisfait les deux), et aucun routeur
// ne prend la forme <id>-<rang> d'un routeur de service.
func TestR_D5_16_TheFixedRouteHasTheTopPriorityAndNoServiceRouterName(t *testing.T) {
	plain := fixedRouters(t, mustFixed(t, fixedRoute(nil)))
	if router := plain["product-admin_example_org"]; len(plain) != 1 || router["priority"] != FixedPriority || router["rule"] != "Host(`admin.example.org`)" {
		t.Fatalf("routers %v", plain)
	}
	withSSO := fixedRouters(t, mustFixed(t, fixedRoute(&fixedSSO)))
	openRouter, closedRouter := withSSO["product-admin_example_org-open"], withSSO["product-admin_example_org"]
	if len(withSSO) != 2 || openRouter["priority"] != FixedPriority || closedRouter["priority"] != FixedPriority {
		t.Fatalf("open %v, closed %v", openRouter["priority"], closedRouter["priority"])
	}
	open := "Host(`admin.example.org`) && (PathPrefix(`/agent/`) || PathPrefix(`/ping/`) || PathPrefix(`/statut`) || " +
		"PathPrefix(`/releases/`) || PathPrefix(`/assets/`) || PathPrefix(`/theme.js`) || PathPrefix(`/favicon.svg`))"
	closed := "Host(`admin.example.org`) && !PathPrefix(`/agent/`) && !PathPrefix(`/ping/`) && !PathPrefix(`/statut`) && " +
		"!PathPrefix(`/releases/`) && !PathPrefix(`/assets/`) && !PathPrefix(`/theme.js`) && !PathPrefix(`/favicon.svg`)"
	if openRouter["rule"] != open || closedRouter["rule"] != closed {
		t.Fatalf("rules not complementary:\nopen   %v\nclosed %v", openRouter["rule"], closedRouter["rule"])
	}
	for name := range withSSO {
		index := strings.LastIndex(name, "-")
		if _, err := strconv.Atoi(name[index+1:]); err == nil {
			t.Errorf("router %s has the name of a service router", name)
		}
	}
	if _, err := FixedRoutesFileOf(FixedRoute{Name: "svc_1-2", Hosts: []string{"admin.example.org"}, Target: "http://h:8080"}); err == nil {
		t.Fatal("a name of a service router is accepted")
	}
}

// R-D5-9 : en SSO, le SSO passe avant le secret (il ne doit pas le voir), et
// le secret n'est qu'une référence ; les chemins ouverts n'ont ni l'un ni
// l'autre : avec le secret sans le SSO, un en-tête d'identité forgé serait cru.
func TestR_D5_9_TheOpenPathsCarryNeitherTheSSONorTheSecret(t *testing.T) {
	routers := fixedRouters(t, mustFixed(t, fixedRoute(&fixedSSO)))
	closed, _ := routers["product-admin_example_org"]["middlewares"].([]any)
	if len(closed) != 3 || closed[0] != "product-sso" || closed[1] != "product-secret" {
		t.Fatalf("interface middlewares %v", closed)
	}
	open, _ := routers["product-admin_example_org-open"]["middlewares"].([]any)
	if len(open) != 1 || open[0] != "product-headers" {
		t.Fatalf("open paths middlewares %v", open)
	}
}

// Une entrée qui sortirait de sa ligne ou de ses guillemets ne rend rien ;
// une valeur d'en-tête qui n'a pas la forme d'une référence (un secret écrit
// en clair) non plus.
func TestFixedRoutesFileOf_RefusesWhatCannotBeWrittenSafely(t *testing.T) {
	cases := map[string]func(*FixedRoute){
		"aucun hôte":                func(r *FixedRoute) { r.Hosts = nil },
		"hôte hors forme":           func(r *FixedRoute) { r.Hosts = []string{"Admin.example.org"} },
		"hôte qui ferme la règle":   func(r *FixedRoute) { r.Hosts = []string{"a`) || Host(`b"} },
		"cible avec un chemin":      func(r *FixedRoute) { r.Target = "http://host.docker.internal:8080/x" },
		"cible sans port":           func(r *FixedRoute) { r.Target = "http://host.docker.internal" },
		"cible qui ferme sa chaîne": func(r *FixedRoute) { r.Target = "http://a\":8080" },
		"sso avec guillemet":        func(r *FixedRoute) { r.SSO.ForwardAuth = "http://authelia:9091/\"x" },
		"sso avec identifiants":     func(r *FixedRoute) { r.SSO.ForwardAuth = "http://u:p@authelia:9091/" },
		"sso avec requête":          func(r *FixedRoute) { r.SSO.ForwardAuth = "http://authelia:9091/?rd=x" },
		"sso hors http":             func(r *FixedRoute) { r.SSO.ForwardAuth = "file:///etc/passwd" },
		"secret en clair":           func(r *FixedRoute) { r.SSO.SecretValue = "a7f3c9d14be2a7f3c9d14be2a7f3c9d14be2" },
		"secret entre accolades":    func(r *FixedRoute) { r.SSO.SecretValue = "{{a7f3c9d14be2}}" },
		"secret avec retour":        func(r *FixedRoute) { r.SSO.SecretValue = "{{a}}\nb: c" },
		"en-tête hors forme":        func(r *FixedRoute) { r.SSO.SecretHeader = "X-A: b" },
		"tout ouvert":               func(r *FixedRoute) { r.SSO.OpenPaths = []string{"/"} },
		"chemin qui ferme la règle": func(r *FixedRoute) { r.SSO.OpenPaths = []string{"/a`)"} },
		"aucun chemin ouvert":       func(r *FixedRoute) { r.SSO.OpenPaths = nil },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			sso := fixedSSO
			sso.OpenPaths = append([]string(nil), fixedSSO.OpenPaths...)
			route := fixedRoute(&sso)
			change(&route)
			if text, err := FixedRoutesFileOf(route); err == nil {
				t.Fatalf("rendered:\n%s", text)
			}
		})
	}
}
