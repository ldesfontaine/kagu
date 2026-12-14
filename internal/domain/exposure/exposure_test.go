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

func TestExplain_AnExpectedPortIsExplainedLastAndOverAnyReach(t *testing.T) {
	facts := Facts{Expected: []Expected{{Port: 9100, Protocol: hostconn.ProtocolTCP, Note: "exporter"}}}
	for _, reach := range hostconn.Reaches() {
		got := Explain(hostconn.Listener{Port: 9100, Reach: reach}, facts)
		if got.Kind != ByExpected || got.Note != "exporter" {
			t.Errorf("9100 %s : %+v", reach, got)
		}
	}
	// Le protocole compte : 9100/udp n'est pas celui qu'on attend.
	if got := Explain(hostconn.Listener{Port: 9100, Protocol: hostconn.ProtocolUDP, Reach: hostconn.ReachAny}, facts); got.Kind != Unexplained {
		t.Errorf("9100/udp : %+v", got)
	}
	// Un conteneur qui publie le port l'explique avant l'opérateur.
	facts.Containers = []container.Container{{Ports: []container.Port{{HostPort: 9100, Protocol: "tcp"}}}}
	if got := Explain(hostconn.Listener{Port: 9100, Reach: hostconn.ReachAny}, facts); got.Kind != ByDocker {
		t.Errorf("9100 publié par Docker : %+v", got)
	}
}

func TestUnexplainedPorts_NeedTheirSightingsAndCountEachPortOnce(t *testing.T) {
	listener := func(port int, reach hostconn.Reach, seen int, kind Kind) Port {
		return Port{Held: hostconn.Held{Listener: hostconn.Listener{Port: port, Reach: reach}, SeenCount: seen}, Explanation: Explanation{Kind: kind}}
	}
	ports := []Port{
		listener(9100, hostconn.ReachAny, 2, Unexplained),
		listener(9100, hostconn.ReachLoopback, 3, Unexplained),
		listener(9200, hostconn.ReachAny, 1, Unexplained),
		listener(22, hostconn.ReachAny, 5, ByExpected),
	}
	if got := unexplainedPorts(ports, MinSightings); len(got) != 1 || got[0].port != 9100 {
		t.Errorf("deux relevés : %+v", got)
	}
	if got := unexplainedPorts(ports, 0); len(got) != 2 {
		t.Errorf("sans seuil : %+v", got)
	}
}

func TestR_E2_1_ALoopbackPublicationDoesNotExplainAPublicListener(t *testing.T) {
	service := directory.Service{
		ID: "svc_db", Name: "db", Origin: directory.OriginContainer,
		Units: []directory.Unit{{Ports: []string{"127.0.0.1:5432:5432", "9000:9000"}}},
	}
	facts := Facts{Services: []directory.Service{service}, Containers: []container.Container{
		{DeclaredServiceID: "svc_db", Ports: []container.Port{{IP: "127.0.0.1", HostPort: 5432, Protocol: "tcp"}}},
		{Ports: []container.Port{{IP: "127.0.0.1", HostPort: 6379, Protocol: "tcp"}}},
		{Ports: []container.Port{{IP: "192.0.2.1", HostPort: 7000, Protocol: "tcp"}}},
	}}
	for _, tc := range []struct {
		port  int
		reach hostconn.Reach
		want  Kind
	}{
		{5432, hostconn.ReachAny, Unexplained}, {5432, hostconn.ReachAddress, Unexplained}, {5432, hostconn.ReachLoopback, ByService},
		{6379, hostconn.ReachAny, Unexplained}, {6379, hostconn.ReachLoopback, ByDocker},
		{7000, hostconn.ReachAny, Unexplained}, {7000, hostconn.ReachAddress, ByDocker}, {7000, hostconn.ReachLoopback, ByDocker},
	} {
		got := Explain(hostconn.Listener{Port: tc.port, Reach: tc.reach}, facts)
		if got.Kind != tc.want || (tc.want == ByService && got.ServiceID != "svc_db") {
			t.Errorf("%d sur %s : %+v, %s attendu", tc.port, tc.reach, got, tc.want)
		}
	}
	if got := Explain(hostconn.Listener{Port: 9000, Reach: hostconn.ReachAny}, facts); got.Kind != ByService {
		t.Errorf("9000 publié sans adresse : %+v", got)
	}
}
