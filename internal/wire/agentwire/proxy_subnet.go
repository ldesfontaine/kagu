package agentwire

import (
	"errors"
	"net/netip"
	"slices"
)

// La plage du réseau d'un service avec le proxy (R-D5-15, R-ADR-9) : une /28
// que le serveur tire et garde, connue des deux côtés avant le rendu (elle
// vaut ${proxy_subnet}). Docker ne la choisit jamais.
const ProxySubnetBits = 28

// ErrProxySubnetNotOurs : l'ordre porte une plage sans unité qui rejoigne le
// réseau, une unité qui le rejoint sans plage, ou une plage qui n'est pas
// une /28 privée hors de kagu-proxy.
var ErrProxySubnetNotOurs = errors.New("proxy subnet does not match the units that join the proxy")

// IsProxySubnet dit si subnet est la plage d'un réseau de service : une /28
// IPv4 privée, écrite sous sa forme canonique, qui ne touche pas kagu-proxy.
func IsProxySubnet(subnet string) bool {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() != ProxySubnetBits {
		return false
	}
	seat := netip.MustParsePrefix(ProxySeatSubnet)
	return prefix.String() == subnet && prefix.Masked() == prefix && prefix.Addr().IsPrivate() && !prefix.Overlaps(seat)
}

// CheckOrderProxySubnet juge la plage d'un ordre de déploiement : une unité
// du compose rejoint le réseau du service si et seulement si l'ordre porte
// sa plage. Sans plage, l'agent ne créerait pas le réseau ; sans unité, il
// en créerait un pour rien.
func CheckOrderProxySubnet(params DockerParams) error {
	units, err := composeUnitsIn(params.Compose)
	if err != nil {
		return err
	}
	joins := slices.ContainsFunc(units, func(unit ComposeUnit) bool { return unit.JoinProxy })
	if joins != (params.ProxySubnet != "") || (joins && !IsProxySubnet(params.ProxySubnet)) {
		return ErrProxySubnetNotOurs
	}
	return nil
}
