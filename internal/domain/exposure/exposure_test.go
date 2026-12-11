package exposure

import (
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

func TestExplain_DockerPublishesWhatNobodyDeclared(t *testing.T) {
	facts := Facts{Containers: []container.Container{
		{Ports: []container.Port{{HostPort: 9000, Protocol: "tcp"}}},
		{ArchivedAt: time.Unix(1, 0), Ports: []container.Port{{HostPort: 9001, Protocol: "tcp"}}},
	}}
	if got := Explain(hostconn.Listener{Port: 9000, Reach: hostconn.ReachAny}, facts); got.Kind != ByDocker {
		t.Errorf("9000 : %+v", got)
	}
	if got := Explain(hostconn.Listener{Port: 9001, Reach: hostconn.ReachAny}, facts); got.Kind != Unexplained {
		t.Errorf("9001, conteneur archivé : %+v", got)
	}
	// Le protocole compte : un port TCP publié n'explique pas le même port en UDP.
	if got := Explain(hostconn.Listener{Port: 9000, Protocol: hostconn.ProtocolUDP, Reach: hostconn.ReachAny}, facts); got.Kind != Unexplained {
		t.Errorf("9000/udp : %+v", got)
	}
}

func TestExplain_TheProductPortsAreTheInterfaceAndTheProxy(t *testing.T) {
	loopback := Interface{Port: 8080, Reach: hostconn.ReachLoopback}
	onServer := Facts{IsServerMachine: true, Interface: loopback}
	if got := Explain(hostconn.Listener{Port: 8080, Reach: hostconn.ReachLoopback}, onServer); got.Kind != ByProduct {
		t.Errorf("8080 sur la machine de Kagu : %+v", got)
	}
	// Même port, autre portée : ce n'est pas l'interface.
	if got := Explain(hostconn.Listener{Port: 8080, Reach: hostconn.ReachAny}, onServer); got.Kind != Unexplained {
		t.Errorf("8080 sur toutes les adresses : %+v", got)
	}
	if got := Explain(hostconn.Listener{Port: 8080, Protocol: hostconn.ProtocolUDP, Reach: hostconn.ReachLoopback}, onServer); got.Kind != Unexplained {
		t.Errorf("8080/udp : %+v", got)
	}
	elsewhere := Facts{Interface: loopback}
	if got := Explain(hostconn.Listener{Port: 8080, Reach: hostconn.ReachLoopback}, elsewhere); got.Kind != Unexplained {
		t.Errorf("8080 ailleurs : %+v", got)
	}
	if got := Explain(hostconn.Listener{Port: 443, Reach: hostconn.ReachAny}, elsewhere); got.Kind != Unexplained {
		t.Errorf("443 sans proxy : %+v", got)
	}
	proxy := directory.Service{ID: "svc_proxy", Name: proxymodel.Name, Origin: directory.OriginCompose, Provides: []directory.Capability{directory.CapabilityProxy}}
	if got := Explain(hostconn.Listener{Port: 443, Reach: hostconn.ReachAny}, Facts{Services: []directory.Service{proxy}}); got.Kind != ByProduct {
		t.Errorf("443 sur la machine du proxy : %+v", got)
	}
}
