package deploy

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La route d'un service part avec son ordre de déploiement (R-D5-5) : ses
// adresses routed, typées, et le fichier que le serveur en rend ; l'agent le
// rend à nouveau et compare. Elle fait partie de la version (R-D5-12) :
// l'instantané garde ses adresses, revenir à une version revient à elles.

// ErrAddressUnroutable : une adresse routed que l'agent refuserait (une
// unité qui n'est pas du service, un port, un hôte ou un chemin qui ne
// s'écrit pas dans une route). Rien ne part.
var ErrAddressUnroutable = refusal.Invalid("deploy.address_unroutable", "a routed address does not aim at a unit of the service and its port, or cannot be written in a route")

// RouteAddressesOf rend les adresses que Kagu route (AddressRouted), typées,
// triées par hôte puis chemin : la même liste rend le même fichier, quel que
// soit l'ordre de lecture. Une adresse vérifiée seulement n'y est jamais.
// Une adresse qui demande le SSO prend celui de la machine (sso, SSOOf) ;
// sans lui (retiré, ou deux déclarés), rien ne part et le refus nomme le SSO
// (address.sso_unavailable) : la route ne s'ouvre pas en silence.
func RouteAddressesOf(addresses []directory.Address, sso *directory.SSOGuard) ([]agentwire.RouteAddress, error) {
	var routed []agentwire.RouteAddress
	for _, address := range addresses {
		if address.Kind != directory.AddressRouted {
			continue
		}
		typed := agentwire.RouteAddress{
			Host: address.Host, Path: address.Path, Unit: address.UnitName, Port: address.Port,
			NoIndex: address.NoIndex, BasicUser: address.BasicUser,
		}
		if address.SSO {
			if sso == nil {
				return nil, directory.ErrAddressSSOUnavailable
			}
			typed.SSO = sso.RouteSSOOf()
		}
		routed = append(routed, typed)
	}
	slices.SortFunc(routed, func(a, b agentwire.RouteAddress) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.Path, b.Path))
	})
	return routed, nil
}

// routeOf rend la route que l'ordre porte, par le rendu de l'agent
// (agentwire.RenderRoute) : le serveur n'envoie pas ce que l'agent
// refuserait. Chaque adresse vise une unité du service envoyé.
func routeOf(sent directory.Service, addresses []agentwire.RouteAddress) (string, error) {
	for _, address := range addresses {
		if !slices.ContainsFunc(sent.Units, func(unit directory.Unit) bool { return unit.Name == address.Unit }) {
			return "", ErrAddressUnroutable
		}
	}
	route, err := agentwire.RenderRoute(sent.ID, addresses)
	if err != nil {
		return "", ErrAddressUnroutable
	}
	return route, nil
}

// VersionAddresses rend les adresses qu'une version routait, parmi celles que
// le service tient encore (held, RouteAddressesOf) : un retour ne remet pas
// une adresse retirée depuis, ni un hôte passé à un autre service (R-D5-2),
// et garde ce que chaque adresse demande aujourd'hui.
// Une version sans adresse n'en rend aucune : sa route se retire.
func VersionAddresses(snapshot json.RawMessage, held []agentwire.RouteAddress) ([]agentwire.RouteAddress, error) {
	var version struct {
		Addresses []agentwire.RouteAddress `json:"addresses"`
	}
	if err := json.Unmarshal(snapshot, &version); err != nil {
		return nil, fmt.Errorf("decode release snapshot: %w", err)
	}
	var kept []agentwire.RouteAddress
	for _, address := range version.Addresses {
		index := slices.IndexFunc(held, func(own agentwire.RouteAddress) bool { return own.Host == address.Host && own.Path == address.Path })
		if index < 0 {
			continue
		}
		// Ce que l'adresse demande devant le service est celui d'aujourd'hui :
		// un retour ne retire ni un mot de passe ni le SSO (R-D5-21).
		own := held[index]
		address.NoIndex, address.SSO, address.BasicUser = own.NoIndex, own.SSO, own.BasicUser
		kept = append(kept, address)
	}
	return kept, nil
}
