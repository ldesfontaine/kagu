package directory

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/container"
)

// Un conteneur observé qui publie sur la boucle locale seule est proposé
// tel quel : 127.0.0.1:hôte:port. Le proposer en hôte:port le ferait
// écouter sur toutes les interfaces au premier déploiement (PREP-T06-10.md,
// P9 : à confirmer dans ce ticket ou dans T06-14).
func TestPortsOf_KeepsTheLoopbackBinding(t *testing.T) {
	published := []container.Port{
		{IP: "127.0.0.1", HostPort: 5432, ContainerPort: 5432, Protocol: "tcp"},
		{IP: "0.0.0.0", HostPort: 8081, ContainerPort: 80, Protocol: "tcp"},
		{IP: "::", HostPort: 8081, ContainerPort: 80, Protocol: "tcp"},
		{IP: "127.0.0.1", HostPort: 5353, ContainerPort: 53, Protocol: "udp"},
	}
	want := []string{"127.0.0.1:5432:5432", "8081:80", "127.0.0.1:5353:53/udp"}
	if got := portsOf(published); !slices.Equal(got, want) {
		t.Fatalf("ports %v, want %v", got, want)
	}
}
