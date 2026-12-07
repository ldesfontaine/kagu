package deploy_test

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-ADR-9 : le serveur passe join_proxy de l'annuaire au rendu. L'unité qui
// porte une adresse rejoint le réseau de son service ; la base reste sur le
// réseau par défaut ; l'agent accepte le fichier.
func TestR_ADR_9_RenderJoinsTheServiceNetwork(t *testing.T) {
	service := nextcloud()
	service.Units[0].JoinProxy = true
	compose, dataDirs, err := deploy.Render(service, "")
	if err != nil {
		t.Fatal(err)
	}
	var read struct {
		Services map[string]struct {
			Networks   []string `yaml:"networks"`
			ExtraHosts []string `yaml:"extra_hosts"`
		} `yaml:"services"`
		Networks map[string]struct {
			External bool `yaml:"external"`
		} `yaml:"networks"`
	}
	if err := yaml.Unmarshal(compose, &read); err != nil {
		t.Fatal(err)
	}
	own := agentwire.ProxyNetworkOf(service.ID)
	if got := read.Services["app"].Networks; !slices.Equal(got, []string{"default", own}) {
		t.Errorf("app networks %v, want [default %s]", got, own)
	}
	if got := read.Services["db"].Networks; got != nil {
		t.Errorf("db networks %v, want none", got)
	}
	for name, unit := range read.Services {
		if unit.ExtraHosts != nil {
			t.Errorf("%s: extra_hosts in a service that does not provide the proxy", name)
		}
	}
	if len(read.Networks) != 1 || !read.Networks[own].External {
		t.Errorf("file-level networks %v, want only %s external", read.Networks, own)
	}
	if err := agentwire.CheckCompose(string(compose), service.ComposeProject, service.ID, dataDirs, nil); err != nil {
		t.Fatalf("the agent refuses the file: %v", err)
	}
}
