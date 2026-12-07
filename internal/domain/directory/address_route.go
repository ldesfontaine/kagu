package directory

import (
	"slices"
	"strconv"

	"github.com/ldesfontaine/kagu/internal/fact/proxyroute"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// RouteReason dit pourquoi une adresse vérifiée seulement n'a pas de texte à
// coller ; vide, la route est rendue.
type RouteReason string

const (
	RouteReasonPortUnknown RouteReason = "port_unknown"
	RouteReasonUnsafe      RouteReason = "unsafe"
)

// Les formes d'une route à coller, telles que la fiche les nomme.
const (
	RouteFormFile   = "file"
	RouteFormLabels = "labels"
	RouteFormServer = "server"
	RouteFormSite   = "site"
)

// Les clés de phrase d'une note de route ; l'écran les traduit.
const (
	RouteNoteLoopback         = "address.route_note_loopback"
	RouteNoteNetwork          = "address.route_note_network"
	RouteNoteNamesTraefik     = "address.route_note_names_traefik"
	RouteNoteCertificateNginx = "address.route_note_certificate_nginx"
	RouteNoteCertificateCaddy = "address.route_note_certificate_caddy"
)

const (
	routeNoteTarget     = "target"
	routerNameFallback  = "service"
	routerNameMaxLength = 40
	routerNameSeparator = "-"
)

// RouteText est une forme rendue : le texte exact à coller.
type RouteText struct {
	Form string
	Text string
}

// RouteNote est une phrase du catalogue et ses arguments.
type RouteNote struct {
	Key  string
	Args map[string]string
}

// AddressRoute est la route que la personne colle dans le proxy en place pour
// une adresse vérifiée seulement. Proxy est celui de la machine (shape.Proxy*) ;
// Target, ce que le proxy vise. Reason non vide : Forms est vide, et l'hôte
// n'est jamais recopié.
type AddressRoute struct {
	Proxy  string
	Host   string
	Path   string
	Target string
	Reason RouteReason
	Forms  []RouteText
	Notes  []RouteNote
}

// ProxyProductOf dit quel proxy tient les ports d'une machine, d'après ses
// services : un seul service qui fournit le proxy, reconnu à son image ou à son
// unité systemd. Sans service, ou avec deux produits, il est inconnu : la
// fiche ne donne alors que la cible et le nom.
func ProxyProductOf(machineServices []Service) string {
	var products []string
	for _, service := range machineServices {
		if !service.Definition().ProvidesTheProxy() {
			continue
		}
		for _, unit := range service.Units {
			if product := proxyOfUnit(unit); product != "" && !slices.Contains(products, product) {
				products = append(products, product)
			}
		}
	}
	if len(products) != 1 {
		return shape.ProxyUnknown
	}
	return products[0]
}

func proxyOfUnit(unit Unit) string {
	if reference, err := registry.Parse(unit.Image); err == nil {
		if facts, known := shape.FactsOfImage(reference.Repository, reference.ShortName()); known && facts.Proxy != "" {
			return facts.Proxy
		}
	}
	return shape.ProxyOfSystemdUnit(unit.SystemdUnit)
}

// RoutesOf compose la route de chaque adresse vérifiée seulement d'un service ;
// une adresse que Kagu route (AddressRouted) n'en a pas, et son index porte nil.
// product est celui de ProxyProductOf. Un routeur se nomme comme le service ;
// avec plusieurs adresses, on y ajoute leur rang.
func RoutesOf(service Service, addresses []Address, product string) []*AddressRoute {
	routes := make([]*AddressRoute, len(addresses))
	for index, address := range addresses {
		if address.Kind != AddressChecked {
			continue
		}
		name := routerName(service.Name)
		if len(addresses) > 1 {
			name += routerNameSeparator + strconv.Itoa(index+1)
		}
		route := routeOf(service, address, name, product)
		routes[index] = &route
	}
	return routes
}

func routeOf(service Service, address Address, name, product string) AddressRoute {
	route := AddressRoute{Proxy: product, Host: address.Host, Path: address.Path}
	container, found := containerOf(service, address.UnitName)
	if address.Port == 0 || !found {
		route.Reason = RouteReasonPortUnknown
		return route
	}
	input := proxyroute.Route{Name: name, Host: address.Host, Path: address.Path, Container: container, Port: address.Port}
	route.Target = proxyroute.LoopbackTarget(address.Port)
	var forms []formOfRoute
	switch product {
	case shape.ProxyTraefik:
		route.Target = proxyroute.NetworkTarget(container, address.Port)
		forms = []formOfRoute{{RouteFormFile, proxyroute.TraefikFile}, {RouteFormLabels, proxyroute.TraefikLabels}}
		route.Notes = []RouteNote{targetNote(RouteNoteNetwork, route.Target), {Key: RouteNoteNamesTraefik}}
	case shape.ProxyNginx:
		forms = []formOfRoute{{RouteFormServer, proxyroute.Nginx}}
		route.Notes = []RouteNote{targetNote(RouteNoteLoopback, route.Target), {Key: RouteNoteCertificateNginx}}
	case shape.ProxyCaddy:
		forms = []formOfRoute{{RouteFormSite, proxyroute.Caddy}}
		route.Notes = []RouteNote{targetNote(RouteNoteLoopback, route.Target), {Key: RouteNoteCertificateCaddy}}
	default:
		route.Notes = []RouteNote{targetNote(RouteNoteLoopback, route.Target)}
	}
	for _, wanted := range forms {
		text, err := proxyroute.Render(input, wanted.form)
		if err != nil {
			return AddressRoute{Proxy: product, Reason: RouteReasonUnsafe}
		}
		route.Forms = append(route.Forms, RouteText{Form: wanted.name, Text: text})
	}
	return route
}

type formOfRoute struct {
	name string
	form proxyroute.Form
}

func targetNote(key, target string) RouteNote {
	return RouteNote{Key: key, Args: map[string]string{routeNoteTarget: target}}
}

// containerOf : le nom que le proxy joint pour l'unité ; le nom du conteneur
// s'il est posé, sinon celui de l'unité (l'alias Compose).
func containerOf(service Service, unitName string) (string, bool) {
	for _, unit := range service.Units {
		if unit.Name != unitName {
			continue
		}
		if unit.ContainerName != "" {
			return unit.ContainerName, true
		}
		return unit.Name, true
	}
	return "", false
}

// routerName tire du nom du service un nom de routeur : minuscules, chiffres
// et tirets (shape.Shorten).
func routerName(serviceName string) string {
	if name := shape.Shorten(serviceName, routerNameMaxLength); name != "" {
		return name
	}
	return routerNameFallback
}
