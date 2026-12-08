package agentwire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const routeServiceID = "svc_1"

func routeAddresses() []RouteAddress {
	return []RouteAddress{{Host: "cloud.example.fr", Path: "/", Unit: "app", Port: 80}}
}

func mustRenderRoute(t *testing.T, addresses []RouteAddress) string {
	t.Helper()
	route, err := RenderRoute(routeServiceID, addresses)
	if err != nil {
		t.Fatalf("render %+v: %v", addresses, err)
	}
	return route
}

// R-D5-5 : le champ typé existe dans l'ordre, sous les clés du dossier. Rouge
// tant que DockerParams ne porte ni addresses ni route.
func TestR_D5_5_TheDeployParamsCarryTheTypedAddressesAndTheRoute(t *testing.T) {
	params := reflect.TypeFor[DockerParams]()
	want := map[string]string{"Addresses": "addresses", "Route": "route"}
	for field, key := range want {
		found, ok := params.FieldByName(field)
		if !ok {
			t.Errorf("DockerParams.%s is missing (PREP T07-07)", field)
			continue
		}
		if tag := found.Tag.Get("json"); !strings.HasPrefix(tag, key) || !strings.Contains(tag, "omitempty") {
			t.Errorf("DockerParams.%s: json tag %q, want %q,omitempty : un ordre sans adresse garde les octets d'aujourd'hui", field, tag, key)
		}
	}
	if found, ok := params.FieldByName("Addresses"); ok {
		if found.Type.Kind() != reflect.Slice || found.Type.Elem().Kind() != reflect.Struct {
			t.Fatalf("Addresses is %s: a slice of typed addresses, never free text", found.Type)
		}
		for _, name := range []string{"Host", "Path", "Unit", "Port"} {
			if _, ok := found.Type.Elem().FieldByName(name); !ok {
				t.Errorf("the typed address has no %s", name)
			}
		}
	}
}

// Un ordre sans adresse garde les octets d'aujourd'hui (R-D1-5, même esprit) :
// aucun champ de route n'apparaît dans le JSON.
func TestR_D5_5_AnOrderWithoutAddressKeepsTodaysBytes(t *testing.T) {
	data, err := json.Marshal(DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "addresses") || strings.Contains(string(data), "route") {
		t.Fatalf("an order without address carries route keys: %s", data)
	}
}

// R-D5-5, un test par forme d'adresse : un routeur par adresse, Traefik lit un
// fichier d'objets (http.routers, http.services), jamais de priority, aucun
// « {{ », la même entrée rend les mêmes octets.
func TestR_D5_5_EachAddressFormRendersOneRouterAndNeverPriority(t *testing.T) {
	forms := []struct {
		name      string
		addresses []RouteAddress
		rules     []string
	}{
		{"hôte seul", routeAddresses(), []string{"Host(`cloud.example.fr`)"}},
		{"hôte et chemin", []RouteAddress{{Host: "cloud.example.fr", Path: "/wiki", Unit: "app", Port: 8080}},
			[]string{"Host(`cloud.example.fr`) && PathPrefix(`/wiki`)"}},
		{"chemin à deux étages", []RouteAddress{{Host: "cloud.example.fr", Path: "/a/b", Unit: "app", Port: 80}},
			[]string{"Host(`cloud.example.fr`) && PathPrefix(`/a/b`)"}},
		{"deux chemins du même hôte", []RouteAddress{
			{Host: "cloud.example.fr", Path: "/", Unit: "app", Port: 80},
			{Host: "cloud.example.fr", Path: "/admin", Unit: "db", Port: 5432},
		}, []string{"Host(`cloud.example.fr`)", "Host(`cloud.example.fr`) && PathPrefix(`/admin`)"}},
		{"deux hôtes", []RouteAddress{
			{Host: "a.example.fr", Path: "/", Unit: "app", Port: 80},
			{Host: "b.example.fr", Path: "/", Unit: "app", Port: 80},
		}, []string{"Host(`a.example.fr`)", "Host(`b.example.fr`)"}},
	}
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			route := mustRenderRoute(t, form.addresses)
			if again := mustRenderRoute(t, form.addresses); again != route {
				t.Fatal("the same addresses render two different files")
			}
			if !strings.HasSuffix(route, "\n") || strings.Contains(route, "{{") || strings.Contains(route, "priority") {
				t.Fatalf("a route ends with a newline and carries no template marker nor priority:\n%s", route)
			}
			var file struct {
				HTTP struct {
					Routers map[string]struct {
						Rule        string   `yaml:"rule"`
						EntryPoints []string `yaml:"entryPoints"`
						Service     string   `yaml:"service"`
						TLS         struct {
							CertResolver string `yaml:"certResolver"`
						} `yaml:"tls"`
					} `yaml:"routers"`
					Services map[string]struct {
						LoadBalancer struct {
							Servers []struct {
								URL string `yaml:"url"`
							} `yaml:"servers"`
						} `yaml:"loadBalancer"`
					} `yaml:"services"`
				} `yaml:"http"`
			}
			if err := yaml.Unmarshal([]byte(route), &file); err != nil {
				t.Fatalf("the route is not YAML: %v", err)
			}
			if len(file.HTTP.Routers) != len(form.addresses) {
				t.Fatalf("%d routers for %d addresses", len(file.HTTP.Routers), len(form.addresses))
			}
			var rules []string
			for name, router := range file.HTTP.Routers {
				rules = append(rules, router.Rule)
				if !strings.Contains(name, routeServiceID) {
					t.Errorf("router %q does not carry the service id: two services would share a router name", name)
				}
				if len(router.EntryPoints) != 1 || router.EntryPoints[0] != "websecure" || router.TLS.CertResolver != "letsencrypt" {
					t.Errorf("router %q: entry points %v, resolver %q", name, router.EntryPoints, router.TLS.CertResolver)
				}
				target, ok := file.HTTP.Services[router.Service]
				if !ok || len(target.LoadBalancer.Servers) != 1 || !strings.HasPrefix(target.LoadBalancer.Servers[0].URL, "http://") {
					t.Errorf("router %q: service %q is not a http:// load balancer of one server: %+v", name, router.Service, target)
				}
			}
			for _, want := range form.rules {
				if !contains(rules, want) {
					t.Errorf("no router has the rule %q, got %q", want, rules)
				}
			}
			if err := CheckRoute(route, routeServiceID, form.addresses); err != nil {
				t.Fatalf("the rendered file is refused by its own check: %v", err)
			}
		})
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// Le port du routeur est celui de l'adresse, jamais un autre.
func TestR_D5_5_TheBackendPortIsTheInternalPortOfTheAddress(t *testing.T) {
	route := mustRenderRoute(t, []RouteAddress{{Host: "cloud.example.fr", Path: "/", Unit: "app", Port: 8123}})
	if !strings.Contains(route, ":8123") {
		t.Fatalf("the backend does not name the port 8123:\n%s", route)
	}
}

// R-D5-5 (test qui ferme) : un fichier qui diffère d'un octet est refusé.
// Chaque octet est remplacé, supprimé, doublé : aucune variante ne passe.
func TestR_D5_5_ARouteThatDiffersByOneByteIsRefused(t *testing.T) {
	addresses := []RouteAddress{
		{Host: "cloud.example.fr", Path: "/", Unit: "app", Port: 80},
		{Host: "cloud.example.fr", Path: "/admin", Unit: "app", Port: 8080},
	}
	route := mustRenderRoute(t, addresses)
	if err := CheckRoute(route, routeServiceID, addresses); err != nil {
		t.Fatalf("the rendered file itself is refused: %v", err)
	}
	for index := range len(route) {
		replaced := route[:index] + string(rune(route[index]^0x01)) + route[index+1:]
		deleted := route[:index] + route[index+1:]
		doubled := route[:index+1] + route[index:]
		for name, variant := range map[string]string{"remplacé": replaced, "supprimé": deleted, "doublé": doubled} {
			if variant == route {
				continue
			}
			if CheckRoute(variant, routeServiceID, addresses) == nil {
				t.Fatalf("byte %d %s: the file was accepted\n%s", index, name, variant)
			}
		}
	}
}

// Ce que YAML tiendrait pour équivalent ne passe pas : la comparaison est celle
// des octets, pas celle du sens.
func TestR_D5_5_AnEquivalentButDifferentFileIsRefused(t *testing.T) {
	addresses := routeAddresses()
	route := mustRenderRoute(t, addresses)
	variants := map[string]string{
		"fin de ligne CRLF":      strings.ReplaceAll(route, "\n", "\r\n"),
		"sans retour final":      strings.TrimSuffix(route, "\n"),
		"deux retours finals":    route + "\n",
		"commentaire":            route + "# ajouté\n",
		"début de document":      "---\n" + route,
		"tabulation":             strings.Replace(route, "  ", "\t", 1),
		"ancre":                  strings.Replace(route, "http:", "http: &a", 1),
		"priority":               strings.Replace(route, "      rule:", "      priority: 2147483647\n      rule:", 1),
		"middleware d'un tiers":  strings.Replace(route, "      rule:", "      middlewares: [evil]\n      rule:", 1),
		"vide":                   "",
		"un autre hôte":          strings.ReplaceAll(route, "cloud.example.fr", "kagu.example.fr"),
		"un autre service":       strings.ReplaceAll(route, routeServiceID, "svc_2"),
		"JSON équivalent":        `{"http":{}}`,
		"le fichier d'un autre":  mustRenderOther(t),
		"mêmes octets sans hôte": strings.ReplaceAll(route, "Host(`cloud.example.fr`)", "HostRegexp(`.+`)"),
	}
	for name, variant := range variants {
		if CheckRoute(variant, routeServiceID, addresses) == nil {
			t.Errorf("%s: the file was accepted", name)
		}
	}
}

func mustRenderOther(t *testing.T) string {
	t.Helper()
	route, err := RenderRoute(routeServiceID, []RouteAddress{{Host: "other.example.fr", Path: "/", Unit: "app", Port: 80}})
	if err != nil {
		t.Fatal(err)
	}
	return route
}

// Piège du ticket : Traefik lit ses fichiers dynamiques comme des gabarits Go.
// Un « {{ » dans une valeur, ou dans le fichier reçu, est refusé ; seul
// {{kagu:…}} existe, et l'agent le remplit avant que Traefik ne lise : une route
// de service n'en porte aucun (le secret du SSO n'y est jamais, R-D5-9).
func TestR_D5_5_NoTemplateMarkerSurvivesInARoute(t *testing.T) {
	for _, host := range []string{"{{.Env}}.example.fr", "a{{b.example.fr", "a.example.fr}}", "{{kagu:KAGU_FORWARD_SECRET}}.example.fr"} {
		if route, err := RenderRoute(routeServiceID, []RouteAddress{{Host: host, Path: "/", Unit: "app", Port: 80}}); err == nil {
			t.Errorf("host %q rendered:\n%s", host, route)
		}
	}
	for _, path := range []string{"/{{x}}", "/a{{", "/{{kagu:KAGU_FORWARD_SECRET}}"} {
		if route, err := RenderRoute(routeServiceID, []RouteAddress{{Host: "a.example.fr", Path: path, Unit: "app", Port: 80}}); err == nil {
			t.Errorf("path %q rendered:\n%s", path, route)
		}
	}
	addresses := routeAddresses()
	route := mustRenderRoute(t, addresses)
	for _, marker := range []string{"{{", "{{ .Env }}", "{{kagu:KAGU_FORWARD_SECRET}}", "{{kagu:X}}"} {
		forged := strings.Replace(route, "      rule:", "      # "+marker+"\n      rule:", 1)
		if CheckRoute(forged, routeServiceID, addresses) == nil {
			t.Errorf("a route keeping %q was accepted", marker)
		}
	}
}

// Chaque valeur est jugée avant d'être écrite : ce qu'un annuaire corrompu, un
// fichier d'apply ou un jeton pourraient porter n'ajoute ni règle, ni
// middleware, ni routeur (patron de hostileValues, compose_test.go).
func TestR_D5_5_AHostileValueNeverReachesTheFile(t *testing.T) {
	hosts := []string{
		"", "A.example.fr", "a.example.fr`) || Host(`b.example.fr", "a b.example.fr", "a.example.fr\n", "a.example.fr\r",
		"a$b.example.fr", "-a.example.fr", "a..example.fr", "a.example.fr.", "a_b.example.fr", "a.example.fr:8443",
		"*.example.fr", "a.example.fr/x", "a.example.fr#x", "a.example.fr?x", "a@example.fr", "[::1]x", "é.example.fr",
		"a.example.fr\"", "a.example.fr'", "a.example.fr;", "a.example.fr,b.example.fr", "a.example.fr\x00",
		strings.Repeat("a", 64) + ".example.fr", strings.Repeat("a.", 130) + "fr",
	}
	paths := []string{
		"", "wiki", "/a`b", "/a b", "/a\n", "/a\r", "/../x", "/a/../b", "/a/./b", "/a?x=1", "/a#f", "//a", "/a//b",
		"/a\x00", "/a\"", "/a'", "/a$b", "/" + strings.Repeat("a", 300), "/é", "/a%2e%2e/b", "/a%00",
	}
	units := []string{"", "App", "a/b", "..", "a b", "a`b", strings.Repeat("a", 65)}
	ports := []int{0, -1, 65536, 99999}
	valid := RouteAddress{Host: "a.example.fr", Path: "/", Unit: "app", Port: 80}
	try := func(label string, mutate func(*RouteAddress)) {
		address := valid
		mutate(&address)
		if route, err := RenderRoute(routeServiceID, []RouteAddress{address}); err == nil {
			t.Errorf("%s rendered:\n%s", label, route)
		}
	}
	for _, host := range hosts {
		try("host "+host, func(a *RouteAddress) { a.Host = host })
	}
	for _, path := range paths {
		try("path "+path, func(a *RouteAddress) { a.Path = path })
	}
	for _, unit := range units {
		try("unit "+unit, func(a *RouteAddress) { a.Unit = unit })
	}
	for _, port := range ports {
		try("port", func(a *RouteAddress) { a.Port = port })
	}
	for _, id := range []string{"", "../x", "svc 1", "svc\n1", "svc_1`"} {
		if route, err := RenderRoute(id, []RouteAddress{valid}); err == nil {
			t.Errorf("service id %q rendered:\n%s", id, route)
		}
	}
}

// Une borne par ordre, comme pour les unités et le compose : le nombre
// d'adresses et la taille du fichier.
func TestR_D5_5_TheNumberOfAddressesIsBounded(t *testing.T) {
	many := make([]RouteAddress, 1000)
	for index := range many {
		many[index] = RouteAddress{Host: "h" + strings.Repeat("a", index%20) + ".example.fr", Path: "/p" + strings.Repeat("b", index%50), Unit: "app", Port: 80}
	}
	if route, err := RenderRoute(routeServiceID, many); err == nil && len(route) <= MaxComposeBytes {
		t.Fatalf("1000 addresses rendered a %d-byte file: the order has no bound", len(route))
	}
	// Deux fois la même adresse : le couple (hôte, chemin) est unique (R-D5-2).
	twice := []RouteAddress{routeAddresses()[0], routeAddresses()[0]}
	if route, err := RenderRoute(routeServiceID, twice); err == nil {
		t.Fatalf("the same address twice rendered:\n%s", route)
	}
}

// Aucune adresse, aucune route : un fichier vide ne s'écrit pas, il se retire
// (le retour à une version sans adresse retire la route, R-D5-4).
func TestR_D5_4_NoAddressRendersNoRoute(t *testing.T) {
	route, err := RenderRoute(routeServiceID, nil)
	if err == nil && route != "" {
		t.Fatalf("no address rendered a file:\n%s", route)
	}
	if err := CheckRoute("", routeServiceID, nil); err != nil {
		t.Fatalf("an order without address and without route is the normal one: %v", err)
	}
	if CheckRoute("http:\n", routeServiceID, nil) == nil {
		t.Fatal("a route without address was accepted")
	}
}
