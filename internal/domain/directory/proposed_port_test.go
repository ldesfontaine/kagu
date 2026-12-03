package directory_test

import (
	"context"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

func proposedHostPortOn(t *testing.T, b *bench, machineID string) int {
	t.Helper()
	port, err := b.directory.ProposedHostPortOn(context.Background(), machineID)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// publishing rend un conteneur relevé qui publie ces ports hôte.
func publishing(id, name string, ports ...container.Port) container.Observed {
	observed := composeContainerOf(id, name, "other", name, "nginx:1.27")
	observed.Ports = ports
	return observed
}

func tcp(hostPort, containerPort int) container.Port {
	return container.Port{HostPort: hostPort, ContainerPort: containerPort, Protocol: "tcp"}
}

func declareWithPorts(t *testing.T, b *bench, machineID, name string, ports ...string) {
	t.Helper()
	mustCreate(t, b, directory.ServiceDefinition{
		MachineID: machineID, Name: name, Nature: directory.NatureApplication, Origin: directory.OriginCompose,
		ComposeProject: name,
		Units:          []directory.UnitDefinition{{Name: "app", Image: "nginx", Version: "1.27", Ports: ports}},
	})
}

// R-D1-11 : sans proxy, le port publié proposé n'est jamais 8080 (le port de
// serve) ; c'est le premier libre de la machine à partir de 8081. « Pris » =
// publié par un conteneur relevé ou déclaré sur la machine (QA-34, étape 6).
func TestR_D1_11_TheProposedPortIsTheFirstFreeFrom8081(t *testing.T) {
	ctx := context.Background()

	t.Run("une machine vide", func(t *testing.T) {
		b := newBench(t)
		if got := proposedHostPortOn(t, b, remoteID); got != 8081 {
			t.Errorf("proposed %d, want 8081", got)
		}
	})

	t.Run("8080 pris ne change rien : jamais 8080, 8081 est libre", func(t *testing.T) {
		b := newBench(t)
		declareWithPorts(t, b, remoteID, "blog", "8080:80")
		if got := proposedHostPortOn(t, b, remoteID); got != 8081 {
			t.Errorf("proposed %d, want 8081", got)
		}
	})

	t.Run("8081 déclaré : 8082", func(t *testing.T) {
		b := newBench(t)
		declareWithPorts(t, b, remoteID, "blog", "8081:80")
		if got := proposedHostPortOn(t, b, remoteID); got != 8082 {
			t.Errorf("proposed %d, want 8082", got)
		}
	})

	t.Run("8081 publié par un conteneur relevé : 8082", func(t *testing.T) {
		b := newBench(t)
		if err := b.containers.Record(ctx, remoteID, inventoryOf(publishing(containerID1, "web", tcp(8081, 80)))); err != nil {
			t.Fatal(err)
		}
		if got := proposedHostPortOn(t, b, remoteID); got != 8082 {
			t.Errorf("proposed %d, want 8082", got)
		}
	})

	// Le piège : hostPorts (observed_links.go:60) ne lit que les unités d'un
	// service déclaré. Un conteneur que personne n'a déclaré tient son port.
	t.Run("un conteneur non déclaré tient son port", func(t *testing.T) {
		b := newBench(t)
		if err := b.containers.Record(ctx, remoteID, inventoryOf(
			publishing(containerID1, "stray", tcp(8081, 80)),
			publishing(containerID2, "stray2", tcp(8082, 80)),
		)); err != nil {
			t.Fatal(err)
		}
		if got := proposedHostPortOn(t, b, remoteID); got != 8083 {
			t.Errorf("proposed %d, want 8083", got)
		}
	})

	t.Run("déclaré et publié se cumulent, le premier trou est pris", func(t *testing.T) {
		b := newBench(t)
		declareWithPorts(t, b, remoteID, "blog", "8081:80", "8083:81")
		if err := b.containers.Record(ctx, remoteID, inventoryOf(publishing(containerID1, "web", tcp(8082, 80), tcp(8084, 80)))); err != nil {
			t.Fatal(err)
		}
		if got := proposedHostPortOn(t, b, remoteID); got != 8085 {
			t.Errorf("proposed %d, want 8085", got)
		}
	})

	t.Run("un port lié à 127.0.0.1 est pris aussi", func(t *testing.T) {
		b := newBench(t)
		loopback := container.Port{IP: "127.0.0.1", HostPort: 8081, ContainerPort: 80, Protocol: "tcp"}
		if err := b.containers.Record(ctx, remoteID, inventoryOf(publishing(containerID1, "web", loopback))); err != nil {
			t.Fatal(err)
		}
		if got := proposedHostPortOn(t, b, remoteID); got != 8082 {
			t.Errorf("proposed %d, want 8082", got)
		}
	})

	t.Run("un port du conteneur seul n'est pas publié", func(t *testing.T) {
		b := newBench(t)
		declareWithPorts(t, b, remoteID, "blog", "80", "8081/tcp")
		if got := proposedHostPortOn(t, b, remoteID); got != 8081 {
			t.Errorf("proposed %d, want 8081 (« 80 » et « 8081/tcp » sont des ports du conteneur)", got)
		}
	})

	t.Run("les ports d'une autre machine ne comptent pas", func(t *testing.T) {
		b := newBench(t)
		declareWithPorts(t, b, machine.LocalID, "blog", "8081:80")
		if err := b.containers.Record(ctx, machine.LocalID, inventoryOf(publishing(containerID1, "web", tcp(8082, 80)))); err != nil {
			t.Fatal(err)
		}
		if got := proposedHostPortOn(t, b, remoteID); got != 8081 {
			t.Errorf("proposed %d, want 8081", got)
		}
	})
}

// Quelles que soient les suites prises, jamais 8080 ni un port pris.
func TestR_D1_11_NeverProposesATakenPortOr8080(t *testing.T) {
	b := newBench(t)
	var ports []container.Port
	for port := 8081; port < 8140; port++ {
		ports = append(ports, tcp(port, 80))
	}
	if err := b.containers.Record(context.Background(), remoteID, inventoryOf(publishing(containerID1, "web", ports...))); err != nil {
		t.Fatal(err)
	}
	if got := proposedHostPortOn(t, b, remoteID); got != 8140 {
		t.Errorf("proposed %d with 8081..8139 taken, want 8140", got)
	}
}

func TestProposedHostPort_NothingFreeIsZero(t *testing.T) {
	var taken []int
	for port := 8081; port <= 65535; port++ {
		taken = append(taken, port)
	}
	if got := directory.ProposedHostPort(taken); got != 0 {
		t.Errorf("proposed %d with every port taken, want 0", got)
	}
}

func TestR_ADR_3_ProxyServesOnlyWhenAServiceProvidesIt(t *testing.T) {
	ctx := context.Background()
	b := newBench(t)
	if served, err := b.directory.ProxyServes(ctx, remoteID); err != nil || served {
		t.Fatalf("empty machine: served %v, err %v", served, err)
	}
	mustCreate(t, b, directory.ServiceDefinition{
		MachineID: remoteID, Name: "caddy", Nature: directory.NatureInfra, Origin: directory.OriginCompose,
		ComposeProject: "caddy", Provides: []directory.Capability{directory.CapabilityProxy},
		Units: []directory.UnitDefinition{{Name: "app", Image: "caddy", Version: "2.8"}},
	})
	if served, err := b.directory.ProxyServes(ctx, remoteID); err != nil || !served {
		t.Errorf("with a proxy: served %v, err %v", served, err)
	}
}
