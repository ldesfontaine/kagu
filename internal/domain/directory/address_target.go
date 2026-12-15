package directory

import (
	"slices"
	"strconv"
	"strings"
)

// RouteTarget est ce que le proxy de Kagu vise pour une adresse : l'unité du
// service et le port TCP qu'elle écoute dans son conteneur (D5 §3).
type RouteTarget struct {
	Unit string
	Port int
}

// ProxyIsDeployed dit si la machine porte le proxy de Kagu et s'il tourne :
// un service qui tient la place du proxy (SeatsTheProxy), déployé. Avant cela,
// aucune route n'a où s'écrire ; ses adresses restent « checked » (R-D5-13).
func ProxyIsDeployed(machineServices []Service) bool {
	return slices.ContainsFunc(machineServices, func(service Service) bool {
		return service.SeatsTheProxy() && service.Life == LifeRunning
	})
}

// RouteTarget rend l'unité et le port vers lesquels une adresse du service est
// routée ; faux quand le choix n'est pas sans équivoque. Seul un service
// Compose se route (la route nomme l'alias de l'unité), et jamais celui qui
// tient la place du proxy. Une seule unité qui écoute un seul port : c'est
// elle. S'il y en a plusieurs, celles qui rejoignent le réseau du proxy
// (join_proxy) sont les seules que le proxy joigne ; si le doute reste, rien
// ne se route et l'adresse est « checked » plutôt qu'un port deviné.
func (s Service) RouteTarget() (RouteTarget, bool) {
	if s.Origin != OriginCompose || s.SeatsTheProxy() {
		return RouteTarget{}, false
	}
	var listening, reachable []RouteTarget
	for _, unit := range s.Units {
		for _, port := range containerTCPPortsOf(unit, s.Origin) {
			target := RouteTarget{Unit: unit.Name, Port: port}
			listening = append(listening, target)
			if unit.JoinProxy {
				reachable = append(reachable, target)
			}
		}
	}
	if len(listening) == 1 {
		return listening[0], true
	}
	if len(reachable) == 1 {
		return reachable[0], true
	}
	return RouteTarget{}, false
}

// containerTCPPortsOf rend, sans doublon, les ports TCP que l'unité écoute
// dans son conteneur : ceux d'expose et le côté conteneur de ceux qu'elle
// publie.
func containerTCPPortsOf(unit Unit, origin Origin) []int {
	var ports []int
	add := func(port int) {
		if port > 0 && !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	for _, exposed := range unit.Expose {
		text, protocol, _ := strings.Cut(exposed, "/")
		if number, err := strconv.Atoi(text); err == nil && (protocol == "" || protocol == "tcp") {
			add(number)
		}
	}
	for _, declared := range unit.Ports {
		if _, target, found := publishedPort(declared, origin); found {
			add(target)
		}
	}
	return ports
}
