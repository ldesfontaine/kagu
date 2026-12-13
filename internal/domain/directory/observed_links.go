package directory

import (
	"context"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/link"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Observer dit ce que les agents ont vu joindre les ports de leur hôte
// (hostconn.Service). nil est toléré.
type Observer interface {
	Seen(machineID string) []link.Sighting
}

// SetObserver branche les connexions vues : sans lui, aucun lien n'est observé.
func (d *Directory) SetObserver(observer Observer) {
	d.observer = observer
}

// observedLinks rapproche ce que la machine a vu joindre ses ports des
// instances du service qui les publient. Un lien observé a pour source un
// compte, une adresse ou Internet, jamais un service : la table de l'hôte
// n'attribue pas de processus (étude services-modèle §2.3, signal 9). Il n'y a
// pas de connexion entre conteneurs, qu'un conteneur ne montre pas à l'hôte.
func (d *Directory) observedLinks(ctx context.Context, owner Service) ([]link.Link, error) {
	if d.observer == nil {
		return nil, nil
	}
	sightings := d.observer.Seen(owner.MachineID)
	if len(sightings) == 0 {
		return nil, nil
	}
	byPort, err := d.hostPorts(ctx, owner)
	if err != nil {
		return nil, err
	}
	var observed []link.Link
	for _, sighting := range sightings {
		key, found := byPort[sighting.Port]
		if !found {
			continue
		}
		from, to := link.Endpoint{MachineID: owner.MachineID, Key: sighting.Source}, link.Endpoint{MachineID: owner.MachineID, Key: key}
		observed = append(observed, link.Link{
			ID: link.ObservedID(from, to, sighting.Port), From: from, To: to,
			Nature: link.NatureTraffic, Proof: link.ProofObserved, Signal: link.SignalHostConnection,
			Port: sighting.Port, FirstSeen: sighting.FirstSeen, LastSeen: sighting.LastSeen,
		})
	}
	return observed, nil
}

// hostPorts rend les ports TCP de l'hôte que les unités du service publient,
// avec la clé de l'unité : ceux que ses conteneurs publient aujourd'hui, et
// ceux que l'opérateur a déclarés (le port d'un binaire, par exemple). Si deux
// unités en réclament un, la première le garde.
func (d *Directory) hostPorts(ctx context.Context, owner Service) (map[int]string, error) {
	ports := map[int]string{}
	var living []container.Container
	if d.containers != nil && owner.Origin != OriginBinary {
		var err error
		if living, err = d.containers.List(ctx, owner.MachineID); err != nil {
			return nil, err
		}
	}
	for _, unit := range owner.Units {
		key := UnitKey(owner, unit)
		if key == "" {
			continue
		}
		for _, declared := range unit.Ports {
			if port, found := declaredHostPort(declared, owner.Origin); found {
				setIfFree(ports, port, key)
			}
		}
		for _, item := range living {
			if container.InstanceKey(item) != key || item.IsArchived() {
				continue
			}
			for _, port := range publishedTCPHostPorts(item) {
				setIfFree(ports, port, key)
			}
		}
	}
	return ports, nil
}

// publishedTCPHostPorts rend les ports TCP de l'hôte qu'un conteneur publie.
func publishedTCPHostPorts(item container.Container) []int {
	var ports []int
	for _, published := range item.Ports {
		if published.HostPort > 0 && published.Protocol != "udp" {
			ports = append(ports, published.HostPort)
		}
	}
	return ports
}

func setIfFree(ports map[int]string, port int, key string) {
	if _, taken := ports[port]; !taken {
		ports[port] = key
	}
}

// declaredHostPort lit un port déclaré (« 8080:80/tcp », « 443 »,
// « 127.0.0.1:5432:5432 ») et rend celui
// de l'hôte. Dans un conteneur, un port seul est celui du conteneur : il n'est
// pas publié, l'hôte n'y voit rien. Pour un binaire, le port seul est celui
// qu'il écoute sur l'hôte. Un port UDP n'est pas dans la table lue.
func declaredHostPort(declared string, origin Origin) (int, bool) {
	published, _, found := publishedPort(declared, origin)
	return published, found
}

// publishedPort lit un port déclaré : le port de l'hôte, celui du conteneur
// (0 pour un binaire, qui n'a que le sien). Un port UDP n'est pas dans la
// table lue.
func publishedPort(declared string, origin Origin) (published, target int, found bool) {
	published, target, protocol, found := publication(declared, origin)
	if protocol == "udp" {
		return 0, 0, false
	}
	return published, target, found
}

// publication lit un port déclaré, quel que soit son protocole ; protocol est
// « tcp » ou « udp ».
func publication(declared string, origin Origin) (published, target int, protocol string, found bool) {
	text, protocol, _ := strings.Cut(strings.TrimPrefix(declared, shape.LoopbackPort), "/")
	if protocol == "" {
		protocol = "tcp"
	}
	hostText, targetText, mapped := strings.Cut(text, ":")
	if !mapped {
		if origin != OriginBinary {
			return 0, 0, "", false
		}
		hostText = text
	}
	published, err := strconv.Atoi(hostText)
	if err != nil || published < 1 || published > 65535 {
		return 0, 0, "", false
	}
	if mapped {
		target, _ = strconv.Atoi(targetText)
	}
	return published, target, protocol, true
}

// HostPort est un port de l'hôte que des unités déclarent publier.
type HostPort struct {
	Port     int
	Protocol string
	// Loopback : publié sur la boucle locale seule (« 127.0.0.1:… »).
	Loopback bool
}

// DeclaredHostPortsOver rend les ports de l'hôte, TCP et UDP, que les unités
// de la définition déclarent publier : ce que l'exposition d'une machine
// explique par le service (R-E2-1).
func (d ServiceDefinition) DeclaredHostPortsOver() []HostPort {
	var ports []HostPort
	for _, unit := range d.Units {
		for _, declared := range unit.Ports {
			if port, _, protocol, found := publication(declared, d.Origin); found {
				ports = append(ports, HostPort{Port: port, Protocol: protocol, Loopback: strings.HasPrefix(declared, shape.LoopbackPort)})
			}
		}
	}
	return ports
}

// PublishedPort est un port qu'un service publie : celui de l'hôte, et celui
// du conteneur qui le reçoit.
type PublishedPort struct {
	Host   int
	Target int
}

// PublishedPorts rend les ports que les unités publient, avec le port du
// conteneur ; DeclaredHostPorts n'en garde que le côté de l'hôte.
func (d ServiceDefinition) PublishedPorts() []PublishedPort {
	var ports []PublishedPort
	for _, unit := range d.Units {
		for _, declared := range unit.Ports {
			if host, target, found := publishedPort(declared, d.Origin); found {
				ports = append(ports, PublishedPort{Host: host, Target: target})
			}
		}
	}
	return ports
}

// DeclaredHostPorts rend les ports de l'hôte que les unités de la définition
// déclarent publier : ce qu'une version fige du port d'un service (R-D2-1).
func (d ServiceDefinition) DeclaredHostPorts() []int {
	var ports []int
	for _, unit := range d.Units {
		for _, declared := range unit.Ports {
			if port, found := declaredHostPort(declared, d.Origin); found {
				ports = append(ports, port)
			}
		}
	}
	return ports
}
