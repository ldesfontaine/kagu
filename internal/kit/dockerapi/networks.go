package dockerapi

import (
	"context"
	"errors"
	"net/netip"
)

// BridgeNetwork : le réseau par défaut de Docker, celui du pont docker0.
const BridgeNetwork = "bridge"

// ErrNoBridgeGateway : le démon ne dit pas la passerelle IPv4 du réseau
// bridge (désactivé par « bridge: none », ou sans IPAM).
var ErrNoBridgeGateway = errors.New("docker bridge network has no IPv4 gateway")

// Network est un réseau de la machine tel que la liste le donne. La liste
// ne nomme pas ses membres : l'appartenance se lit sur chaque conteneur,
// arrêtés compris, ce que l'inspect d'un réseau ne dirait pas.
type Network struct {
	ID       string `json:"Id"`
	Name     string
	Driver   string
	Scope    string
	Internal bool
	Labels   map[string]string
	IPAM     NetworkIPAM
}

// NetworkIPAM : les plages d'un réseau ; seule la passerelle est lue.
type NetworkIPAM struct {
	Config []IPAMConfig
}

type IPAMConfig struct {
	Subnet  string
	Gateway string
}

func (c *Client) ListNetworks(ctx context.Context) ([]Network, error) {
	var list []Network
	if err := c.getJSON(ctx, "/networks", &list); err != nil {
		return nil, err
	}
	return list, nil
}

// BridgeGateway rend l'adresse IPv4 de docker0, la passerelle du réseau
// bridge : celle où un conteneur joint l'hôte par host-gateway.
func (c *Client) BridgeGateway(ctx context.Context) (netip.Addr, error) {
	networks, err := c.ListNetworks(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, network := range networks {
		if network.Name != BridgeNetwork {
			continue
		}
		for _, config := range network.IPAM.Config {
			if gateway, err := netip.ParseAddr(config.Gateway); err == nil && gateway.Is4() {
				return gateway, nil
			}
		}
	}
	return netip.Addr{}, ErrNoBridgeGateway
}
