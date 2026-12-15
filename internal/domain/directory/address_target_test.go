package directory_test

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// R-D5-12 (D5 §3) : l'unité et le port d'une adresse routed sont ceux de
// l'unité qui écoute un port ; en cas de doute, aucun (l'adresse reste
// « checked » : un port deviné exposerait la mauvaise porte).
func TestR_D5_12_TheRouteTargetIsTheUnitThatListens(t *testing.T) {
	cases := []struct {
		name   string
		origin directory.Origin
		units  []directory.Unit
		want   directory.RouteTarget
		found  bool
	}{
		{"published port", directory.OriginCompose, []directory.Unit{{Name: "app", Ports: []string{"8080:80"}}, {Name: "db"}}, directory.RouteTarget{Unit: "app", Port: 80}, true},
		{"loopback and protocol", directory.OriginCompose, []directory.Unit{{Name: "app", Ports: []string{"127.0.0.1:8080:3000/tcp"}}}, directory.RouteTarget{Unit: "app", Port: 3000}, true},
		{"expose", directory.OriginCompose, []directory.Unit{{Name: "app", Expose: []string{"9000/tcp"}}}, directory.RouteTarget{Unit: "app", Port: 9000}, true},
		{"expose and publication of one port", directory.OriginCompose, []directory.Unit{{Name: "app", Expose: []string{"80"}, Ports: []string{"8080:80"}}}, directory.RouteTarget{Unit: "app", Port: 80}, true},
		{"udp only", directory.OriginCompose, []directory.Unit{{Name: "dns", Ports: []string{"5353:53/udp"}, Expose: []string{"53/udp"}}}, directory.RouteTarget{}, false},
		{"no port", directory.OriginCompose, []directory.Unit{{Name: "app"}}, directory.RouteTarget{}, false},
		{"two units, none joins the proxy", directory.OriginCompose, []directory.Unit{{Name: "web", Expose: []string{"80"}}, {Name: "api", Expose: []string{"3000"}}}, directory.RouteTarget{}, false},
		{"two units, one joins the proxy", directory.OriginCompose, []directory.Unit{{Name: "web", Expose: []string{"80"}, JoinProxy: true}, {Name: "api", Expose: []string{"3000"}}}, directory.RouteTarget{Unit: "web", Port: 80}, true},
		{"two units, both join the proxy", directory.OriginCompose, []directory.Unit{{Name: "web", Expose: []string{"80"}, JoinProxy: true}, {Name: "api", Expose: []string{"3000"}, JoinProxy: true}}, directory.RouteTarget{}, false},
		{"two ports of one unit", directory.OriginCompose, []directory.Unit{{Name: "app", Expose: []string{"80", "443"}}}, directory.RouteTarget{}, false},
		{"binary", directory.OriginBinary, []directory.Unit{{Name: "app", Ports: []string{"8080"}}}, directory.RouteTarget{}, false},
		{"container", directory.OriginContainer, []directory.Unit{{Name: "app", Ports: []string{"8080:80"}}}, directory.RouteTarget{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, found := directory.Service{Origin: c.origin, Units: c.units}.RouteTarget()
			if found != c.found || got != c.want {
				t.Fatalf("%+v, %v, want %+v, %v", got, found, c.want, c.found)
			}
		})
	}
}
