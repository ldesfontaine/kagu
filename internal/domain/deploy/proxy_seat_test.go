package deploy_test

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// theProxy : le service du socle qui fournit le proxy, avec une seconde unité
// qui n'a aucune raison de recevoir sa place.
func theProxy() directory.Service {
	return directory.Service{
		ID: "svc_proxy", MachineID: "m1", Name: "proxy", Nature: directory.NatureInfra,
		Origin: directory.OriginCompose, ComposeProject: "socle_proxy-production",
		Mode: directory.ModeManaged, Life: directory.LifeDeclared, Folder: "socle/proxy-production",
		Provides:      []directory.Capability{directory.CapabilityProxy, directory.CapabilityTLS},
		EnvironmentID: "env_socle", ProjectName: "socle", EnvironmentName: "production",
		Units: []directory.Unit{
			{ID: "u_proxy", ServiceID: "svc_proxy", Name: "proxy", Kind: directory.UnitContainer, Image: "docker.io/library/traefik", Version: "v3.5.3", Ports: []string{"80:80", "443:443"}},
			{ID: "u_side", ServiceID: "svc_proxy", Name: "side", Kind: directory.UnitContainer, Image: "alpine", Version: "3.20.3"},
		},
	}
}

type renderedUnit struct {
	Networks   yaml.Node `yaml:"networks"`
	ExtraHosts []string  `yaml:"extra_hosts"`
}

func renderedUnits(t *testing.T, compose []byte) map[string]renderedUnit {
	t.Helper()
	var read struct {
		Services map[string]renderedUnit `yaml:"services"`
	}
	if err := yaml.Unmarshal(compose, &read); err != nil {
		t.Fatal(err)
	}
	return read.Services
}

// R-D5-15 : kagu-proxy est le réseau du proxy seul. Le rendu pose l'adresse
// fixe, la carte et host-gateway sur l'unité « proxy » du service du socle
// qui fournit le proxy, et sur aucune autre.
func TestR_D5_15_TheProxyUnitIsAloneOnTheSharedNetwork(t *testing.T) {
	service := theProxy()
	compose, dataDirs, err := deploy.Render(service, "")
	if err != nil {
		t.Fatal(err)
	}
	units := renderedUnits(t, compose)
	proxy := units["proxy"]
	var networks map[string]struct {
		Address string `yaml:"ipv4_address"`
	}
	if err := proxy.Networks.Decode(&networks); err != nil || len(networks) != 1 || networks["kagu-proxy"].Address != agentwire.ProxySeatAddress {
		t.Errorf("proxy networks %+v (%v), want kagu-proxy alone at %s", networks, err, agentwire.ProxySeatAddress)
	}
	if len(proxy.ExtraHosts) != 1 || proxy.ExtraHosts[0] != "host.docker.internal:host-gateway" {
		t.Errorf("proxy extra_hosts %v", proxy.ExtraHosts)
	}
	if side := units["side"]; side.Networks.Kind != 0 || side.ExtraHosts != nil {
		t.Errorf("the second unit took part of the seat: %+v", side)
	}
	if !strings.Contains(string(compose), "networks:\n  kagu-proxy:\n    external: true") {
		t.Errorf("kagu-proxy is not declared external:\n%s", compose)
	}
	if err := agentwire.CheckCompose(string(compose), service.ComposeProject, service.ID, dataDirs, nil); err != nil {
		t.Fatalf("the agent refuses the file: %v", err)
	}
}

// R-D5-15 : un service ordinaire ne prend pas la place du proxy, quoi qu'il
// nomme ou fournisse ; la forme vient du rendu, pas d'une clé du fichier.
func TestR_D5_15_AnOrdinaryServiceDoesNotTakeTheProxySeat(t *testing.T) {
	notInTheBase := theProxy()
	notInTheBase.ProjectName = "blog"
	notTheProxy := theProxy()
	notTheProxy.Provides = nil
	blog := nextcloud()
	blog.Units[0].Name = "proxy"
	blog.Units[0].DataMounts = nil
	for name, service := range map[string]directory.Service{
		"un proxy hors du socle":         notInTheBase,
		"un service du socle sans proxy": notTheProxy,
		"une unité nommée proxy":         blog,
	} {
		t.Run(name, func(t *testing.T) {
			compose, _, err := deploy.Render(service, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{"ipv4_address", "extra_hosts", "kagu-proxy:", agentwire.ProxySeatAddress} {
				if strings.Contains(string(compose), text) {
					t.Errorf("%q in the file:\n%s", text, compose)
				}
			}
		})
	}
	t.Run("le proxy qui rejoint aussi un réseau de service", func(t *testing.T) {
		service := theProxy()
		service.Units[0].JoinProxy = true
		if _, _, err := deploy.Render(service, ""); err == nil {
			t.Fatal("the proxy unit joined a service network and held the seat")
		}
	})
}
