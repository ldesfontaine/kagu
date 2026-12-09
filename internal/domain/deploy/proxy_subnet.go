package deploy

import (
	"context"
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le réseau d'un service exposé avec le proxy (R-D5-15, R-ADR-9) : sa /28 se
// tire ici, dans la plage réservée de la machine, jamais chez Docker. Elle
// est connue avant le rendu, qui la cite (${proxy_subnet}), et l'ordre la
// porte : l'agent crée le réseau sur elle.

// DefaultServicesRange : la plage réservée d'une machine à sa création. La
// migration 086 la porte en dur dans le défaut de la colonne ; le test de
// migration compare ce que la base rend à cette constante.
const DefaultServicesRange = "172.29.0.0/16"

// DrawProxySubnet rend la première /28 de servicesRange qu'aucun service de la
// machine ne tient (taken) et qui ne touche pas kagu-proxy ;
// directory.ErrProxyRangeFull s'il n'y en a plus. Une plage illisible, ou plus
// étroite qu'une /28, n'en a aucune.
func DrawProxySubnet(servicesRange string, taken []string) (string, error) {
	whole, err := netip.ParsePrefix(servicesRange)
	if err != nil || !whole.Addr().Is4() || whole.Bits() > agentwire.ProxySubnetBits {
		return "", directory.ErrProxyRangeFull
	}
	first := whole.Masked().Addr().As4()
	base := binary.BigEndian.Uint32(first[:])
	blocks := uint32(1) << (agentwire.ProxySubnetBits - whole.Bits())
	blockSize := uint32(1) << (32 - agentwire.ProxySubnetBits)
	for index := range blocks {
		var start [4]byte
		binary.BigEndian.PutUint32(start[:], base+index*blockSize)
		candidate := netip.PrefixFrom(netip.AddrFrom4(start), agentwire.ProxySubnetBits).String()
		if agentwire.IsProxySubnet(candidate) && !slices.Contains(taken, candidate) {
			return candidate, nil
		}
	}
	return "", directory.ErrProxyRangeFull
}

// joinsProxy dit si une unité du service rejoint son réseau avec le proxy.
func joinsProxy(service directory.Service) bool {
	return slices.ContainsFunc(service.Units, func(unit directory.Unit) bool { return unit.JoinProxy })
}

// proxySubnetOf rend la /28 que le rendu cite et que l'ordre porte : celle du
// service, quand une de ses unités rejoint le réseau ; vide sinon.
func proxySubnetOf(service directory.Service) string {
	if !joinsProxy(service) {
		return ""
	}
	return service.ProxySubnet
}

// drawProxySubnet tire la /28 d'un service dont une unité rejoint le réseau
// du proxy et qui n'en a pas encore, sans l'écrire : le plan la montre, le
// geste la garde (holdProxySubnet) avant que l'ordre parte.
func (s *Service) drawProxySubnet(ctx context.Context, service *directory.Service) error {
	if service.ProxySubnet != "" || !joinsProxy(*service) {
		return nil
	}
	servicesRange, taken, err := s.services.MachineProxySubnets(ctx, service.MachineID)
	if err != nil {
		return fmt.Errorf("read proxy subnets: %w", err)
	}
	subnet, err := DrawProxySubnet(servicesRange, taken)
	if err != nil {
		return err
	}
	service.ProxySubnet = subnet
	return nil
}

// holdProxySubnet garde, par l'annuaire, la /28 que l'ordre porte : tirée
// par le plan, ou déjà gardée (rien ne change alors).
func (s *Service) holdProxySubnet(ctx context.Context, sent directory.Service) error {
	subnet := proxySubnetOf(sent)
	if subnet == "" {
		return nil
	}
	return s.declarations.HoldProxySubnet(ctx, sent.ID, subnet)
}
