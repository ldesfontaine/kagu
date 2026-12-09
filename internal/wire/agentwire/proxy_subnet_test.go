package agentwire

import (
	"errors"
	"testing"
)

// R-D5-15 : la plage d'un réseau de service est une /28 IPv4 privée, écrite
// sous sa forme canonique, qui ne touche pas kagu-proxy : l'agent ne crée
// pas, sur l'ordre d'un serveur trompé, un réseau qui chevauche celui du
// proxy ou une adresse publique.
func TestR_D5_15_AServiceSubnetIsAPrivate28OutsideTheProxyNetwork(t *testing.T) {
	for _, subnet := range []string{"172.29.0.0/28", "172.29.255.240/28", "10.0.0.16/28", "192.168.1.32/28", "172.31.254.240/28"} {
		if !IsProxySubnet(subnet) {
			t.Errorf("%q refused", subnet)
		}
	}
	for _, subnet := range []string{
		"", "172.29.0.0/27", "172.29.0.0/29", "172.29.0.1/28", "172.29.0.0", "172.030.0.0/28", " 172.29.0.0/28",
		"198.51.100.0/28", "203.0.113.0/28", "127.0.0.0/28", "169.254.0.0/28",
		"172.31.255.0/28", "172.31.255.128/28", "fd00::/124", "::ffff:172.29.0.0/124",
		"172.29.0.0/28\n--internal", "172.29.0.0/28 --gateway 192.0.2.1",
	} {
		if IsProxySubnet(subnet) {
			t.Errorf("%q accepted", subnet)
		}
	}
}

// R-ADR-9 : l'ordre porte une plage si et seulement si une unité rejoint le
// réseau du service : sans plage, l'agent ne créerait pas le réseau que le
// fichier cite ; sans unité, il en créerait un pour rien ; une plage qui
// n'en est pas une est refusée.
func TestR_ADR_9_TheOrderCarriesA28IfAndOnlyIfAUnitJoins(t *testing.T) {
	joined, _, err := RenderCompose("blog", exposedServiceID, exposedUnits(t))
	if err != nil {
		t.Fatal(err)
	}
	alone := exposedUnits(t)
	alone[0].JoinProxy = false
	plain, _, err := RenderCompose("blog", exposedServiceID, alone)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, compose, subnet string
		ok                    bool
	}{
		{"unité et plage", string(joined), "172.29.0.16/28", true},
		{"ni l'une ni l'autre", string(plain), "", true},
		{"unité sans plage", string(joined), "", false},
		{"plage sans unité", string(plain), "172.29.0.16/28", false},
		{"plage publique", string(joined), "198.51.100.0/28", false},
		{"plage de kagu-proxy", string(joined), "172.31.255.0/28", false},
		{"plage trop large", string(joined), "172.29.0.0/24", false},
	}
	for _, c := range cases {
		err := CheckOrderProxySubnet(DockerParams{ServiceID: exposedServiceID, Project: "blog", Folder: "blog", Compose: c.compose, ProxySubnet: c.subnet})
		if c.ok != (err == nil) || (err != nil && !errors.Is(err, ErrProxySubnetNotOurs)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
