package directory

import (
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

func proxyService(image, systemdUnit string) Service {
	return Service{
		Name: "proxy", Provides: []Capability{CapabilityProxy},
		Units: []Unit{{Name: "proxy", Image: image, SystemdUnit: systemdUnit}},
	}
}

// R-ADR-6 : le produit du proxy se lit de ce que l'annuaire sait ; le doute
// rend « inconnu », qui ne donne que la cible et le nom.
func TestR_ADR_6_TheProxyProductIsReadFromTheServicesOfTheMachine(t *testing.T) {
	cases := map[string]struct {
		services []Service
		want     string
	}{
		"image Traefik":                  {[]Service{proxyService("traefik:v3.5.3", "")}, shape.ProxyTraefik},
		"image nginx":                    {[]Service{proxyService("docker.io/library/nginx:1.27", "")}, shape.ProxyNginx},
		"image Caddy":                    {[]Service{proxyService("caddy:2", "")}, shape.ProxyCaddy},
		"unité nginx":                    {[]Service{proxyService("", "nginx.service")}, shape.ProxyNginx},
		"image inconnue":                 {[]Service{proxyService("haproxy:3", "")}, shape.ProxyUnknown},
		"aucun service":                  {nil, shape.ProxyUnknown},
		"deux produits":                  {[]Service{proxyService("traefik:v3", ""), proxyService("nginx:1", "")}, shape.ProxyUnknown},
		"un service qui n'en est pas un": {[]Service{{Name: "wiki", Units: []Unit{{Name: "wiki", Image: "nginx:1"}}}}, shape.ProxyUnknown},
	}
	for label, test := range cases {
		if got := ProxyProductOf(test.services); got != test.want {
			t.Errorf("%s : %q, %q attendu", label, got, test.want)
		}
	}
}

// Une adresse que Kagu route n'a pas de route à coller ; deux adresses d'un
// service ont deux routeurs de noms différents.
func TestR_ADR_6_RoutesAreOnlyForCheckedAddressesAndRoutersHaveDistinctNames(t *testing.T) {
	service := Service{Name: "My Wiki_2", Units: []Unit{{Name: "app", ContainerName: "wiki-app"}}}
	addresses := []Address{
		{Host: "a.example.org", Path: "/", UnitName: "app", Port: 8080, Kind: AddressChecked},
		{Host: "b.example.org", Path: "/", UnitName: "app", Port: 8080, Kind: AddressRouted},
		{Host: "c.example.org", Path: "/", UnitName: "app", Port: 8080, Kind: AddressChecked},
	}
	routes := RoutesOf(service, addresses, shape.ProxyTraefik, nil)
	if routes[1] != nil {
		t.Errorf("adresse routée : %+v, aucune route attendue", routes[1])
	}
	first, third := routes[0].Forms[1].Text, routes[2].Forms[1].Text
	if first == third || !strings.Contains(first, "routers.my-wiki-2-1.") || !strings.Contains(third, "routers.my-wiki-2-3.") {
		t.Errorf("noms de routeur :\n%s\n%s", first, third)
	}
}

func TestR_ADR_6_AnUnitOfTheAddressThatIsGoneGivesNoRoute(t *testing.T) {
	service := Service{Name: "wiki", Units: []Unit{{Name: "app"}}}
	routes := RoutesOf(service, []Address{{Host: "a.example.org", Path: "/", UnitName: "ancienne", Port: 8080, Kind: AddressChecked}}, shape.ProxyTraefik, nil)
	if routes[0] == nil || routes[0].Reason != RouteReasonPortUnknown || len(routes[0].Forms) != 0 {
		t.Errorf("route %+v : port_unknown attendu", routes[0])
	}
}
