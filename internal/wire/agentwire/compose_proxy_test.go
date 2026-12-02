package agentwire

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// Le réseau du proxy dans le rendu (D1 §5 join_proxy, D5 R-D5-15) : une unité
// qui porte une adresse rejoint le réseau de son service, l'unité du proxy est
// seule sur le réseau partagé. Les dorés de testdata/compose/proxy/ s'écrivent
// avec -update quand le code existe, puis se relisent ligne à ligne.

const (
	exposedServiceID = "svc_blog"
	proxyServiceID   = "svc_proxy"
	proxyAddress     = "172.31.255.2"
	wantExtraHost    = "host.docker.internal:host-gateway"
	proxyGoldenDir   = "testdata/compose/proxy"
)

// exposedUnits : une application qui porte une adresse, et sa base, qui reste
// sur le réseau par défaut du service (D5 §92).
func exposedUnits(t *testing.T) []ComposeUnit {
	t.Helper()
	app := ComposeUnit{Name: "app", Image: "ghost:5.96.0", Ports: []string{"2368"}, DataPath: "/var/lib/ghost/content", JoinProxy: true}
	return []ComposeUnit{app, {Name: "db", Image: "mariadb:11.4"}}
}

// proxyUnits : le modèle du proxy (D5 R-D5-14), une seule unité.
func proxyUnits(t *testing.T) []ComposeUnit {
	t.Helper()
	traefik := ComposeUnit{Name: "traefik", Image: "traefik:v3.5.3", Ports: []string{"80:80", "443:443"}, DataPath: "/data", ProxyAddress: proxyAddress}
	return []ComposeUnit{traefik}
}

func renderProxyCase(t *testing.T, project, serviceID string, units []ComposeUnit) (string, []string) {
	t.Helper()
	compose, dataDirs, err := RenderCompose(project, serviceID, units)
	if err != nil {
		t.Fatal(err)
	}
	return string(compose), dataDirs
}

// readCompose : le fichier rendu, lu comme Compose le lirait.
func readCompose(t *testing.T, compose string) map[string]any {
	t.Helper()
	var read map[string]any
	if err := yaml.Unmarshal([]byte(compose), &read); err != nil {
		t.Fatal(err)
	}
	return read
}

func unitOf(t *testing.T, read map[string]any, name string) map[string]any {
	t.Helper()
	services, _ := read["services"].(map[string]any)
	unit, ok := services[name].(map[string]any)
	if !ok {
		t.Fatalf("no unit %q in %v", name, services)
	}
	return unit
}

// fileNetworks : les réseaux déclarés au niveau du fichier, par nom.
func fileNetworks(t *testing.T, read map[string]any) map[string]any {
	t.Helper()
	networks, ok := read["networks"].(map[string]any)
	if !ok {
		t.Fatalf("no file-level networks: %v", read["networks"])
	}
	return networks
}

// R-ADR-9 : l'unité qui porte une adresse rejoint le réseau de son service,
// déclaré external au niveau du fichier, et jamais le réseau partagé du proxy.
// La base reste sur le réseau par défaut. Aucune unité n'a extra_hosts.
func TestR_ADR_9_EachExposedServiceJoinsItsOwnProxyNetwork(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	read := readCompose(t, compose)
	own := ProxyNetworkOf(exposedServiceID)

	if keysOf(read) != "name,networks,services" {
		t.Errorf("top keys %s", keysOf(read))
	}
	networks := fileNetworks(t, read)
	if keysOf(networks) != own {
		t.Errorf("file-level networks %s, want only %s", keysOf(networks), own)
	}
	if declared, _ := networks[own].(map[string]any); keysOf(declared) != "external" || declared["external"] != true {
		t.Errorf("%s: %v, want external: true and nothing else", own, networks[own])
	}

	app := unitOf(t, read, "app")
	joined, _ := app["networks"].([]any)
	if !slices.Equal(joined, []any{"default", own}) {
		t.Errorf("app networks %v, want [default %s]", app["networks"], own)
	}
	db := unitOf(t, read, "db")
	if _, has := db["networks"]; has {
		t.Errorf("db joins %v: a unit without address stays on the default network", db["networks"])
	}
	for name, unit := range map[string]map[string]any{"app": app, "db": db} {
		if _, has := unit["extra_hosts"]; has {
			t.Errorf("%s: extra_hosts on a unit that does not provide the proxy", name)
		}
	}
	if strings.Contains(compose, "ipv4_address") {
		t.Error("an exposed service writes ipv4_address")
	}
	if slices.Contains(joined, any(brand.ProxyNetwork)) {
		t.Errorf("app joins the shared proxy network %s", brand.ProxyNetwork)
	}

	goldentest.Compare(t, filepath.Join(proxyGoldenDir, "joined.yml"), compose)
	if err := CheckCompose(compose, "blog", exposedServiceID, dataDirs); err != nil {
		t.Fatalf("the agent refuses the file the server renders: %v", err)
	}
}

// R-ADR-9 : deux services exposés ne partagent aucun réseau.
func TestR_ADR_9_TwoExposedServicesShareNoNetwork(t *testing.T) {
	first, _ := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	second, _ := renderProxyCase(t, "wiki", "svc_wiki", exposedUnits(t))
	firstNetworks := fileNetworks(t, readCompose(t, first))
	for name := range fileNetworks(t, readCompose(t, second)) {
		if _, shared := firstNetworks[name]; shared {
			t.Errorf("both services declare %s", name)
		}
	}
}

// R-ADR-9, D5 R-D5-15 : l'unité du proxy est seule sur le réseau partagé, à
// l'adresse fixe, sans le réseau par défaut (une seconde passerelle ferait
// partir la route vers serve par lui), et porte seule la ligne extra_hosts.
func TestR_ADR_9_TheProxyUnitIsAloneOnTheSharedNetwork(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "proxy", proxyServiceID, proxyUnits(t))
	read := readCompose(t, compose)
	shared := brand.ProxyNetwork

	networks := fileNetworks(t, read)
	if keysOf(networks) != shared {
		t.Errorf("file-level networks %s, want only %s", keysOf(networks), shared)
	}
	if declared, _ := networks[shared].(map[string]any); keysOf(declared) != "external" || declared["external"] != true {
		t.Errorf("%s: %v, want external: true and nothing else", shared, networks[shared])
	}

	traefik := unitOf(t, read, "traefik")
	joined, _ := traefik["networks"].(map[string]any)
	if keysOf(joined) != shared {
		t.Errorf("proxy unit networks %v, want only %s", traefik["networks"], shared)
	}
	if address, _ := joined[shared].(map[string]any); keysOf(address) != "ipv4_address" || address["ipv4_address"] != proxyAddress {
		t.Errorf("proxy unit on %s: %v, want ipv4_address %s", shared, joined[shared], proxyAddress)
	}
	hosts, _ := traefik["extra_hosts"].([]any)
	if !slices.Equal(hosts, []any{wantExtraHost}) {
		t.Errorf("extra_hosts %v, want [%s]", traefik["extra_hosts"], wantExtraHost)
	}

	goldentest.Compare(t, filepath.Join(proxyGoldenDir, "proxy.yml"), compose)
	if err := CheckCompose(compose, "proxy", proxyServiceID, dataDirs); err != nil {
		t.Fatalf("the agent refuses the proxy file the server renders: %v", err)
	}
}

// Ce que RenderCompose refuse : une adresse qui n'est pas une IPv4 nue, une
// unité du proxy qui rejoindrait aussi le réseau d'un service, deux unités du
// proxy dans un fichier.
func TestRenderCompose_ProxyFieldsHoldTheirBounds(t *testing.T) {
	traefik := ComposeUnit{Name: "traefik", Image: "traefik:v3.5.3"}
	for _, address := range []string{
		"172.31.255.2/24", "::1", "::ffff:172.31.255.2", "fe80::1%eth0", "not-an-ip",
		"172.31.255.2\n", " 172.31.255.2", "172.31.255.2:80", "172.031.255.2", "0.0.0.0", "${PROXY}",
	} {
		t.Run(address, func(t *testing.T) {
			unit := traefik
			unit.ProxyAddress = address
			if _, _, err := RenderCompose("proxy", proxyServiceID, []ComposeUnit{unit}); !errors.Is(err, ErrComposeProxy) {
				t.Errorf("address %q: %v, want ErrComposeProxy", address, err)
			}
		})
	}
	t.Run("proxy unit joins a service network too", func(t *testing.T) {
		unit := traefik
		unit.JoinProxy, unit.ProxyAddress = true, proxyAddress
		if _, _, err := RenderCompose("proxy", proxyServiceID, []ComposeUnit{unit}); !errors.Is(err, ErrComposeProxy) {
			t.Errorf("%v, want ErrComposeProxy", err)
		}
	})
	t.Run("two proxy units", func(t *testing.T) {
		first := traefik
		first.ProxyAddress = proxyAddress
		second := ComposeUnit{Name: "traefik2", Image: "traefik:v3.5.3", ProxyAddress: "172.31.255.3"}
		if _, _, err := RenderCompose("proxy", proxyServiceID, []ComposeUnit{first, second}); !errors.Is(err, ErrComposeProxy) {
			t.Errorf("%v, want ErrComposeProxy", err)
		}
	})
}

// Une unité sans les deux champs n'écrit ni réseau ni extra_hosts : les
// octets d'aujourd'hui (R-D1-5). Vert dès aujourd'hui : une garde.
func TestRenderCompose_WithoutProxyFieldsWritesNoNetwork(t *testing.T) {
	compose, _, err := RenderCompose("nextcloud", "svc_1", composeUnits())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"networks", "extra_hosts", "ipv4_address"} {
		if bytes.Contains(compose, []byte(key)) {
			t.Errorf("a file without proxy field writes %s", key)
		}
	}
}

// editCompose relit le fichier en nœuds, le change, et l'écrit comme
// RenderCompose l'écrit : sans changement, les octets reviennent identiques
// (le témoin de chaque variante), et l'agent ne refuse donc que le changement.
func editCompose(t *testing.T, compose string, change func(root *yaml.Node)) string {
	t.Helper()
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(compose), &document); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(document.Content[0])
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.String()
}

// valueOf : la valeur d'une clé d'un mapping, nil si absente.
func valueOf(mapping *yaml.Node, key string) *yaml.Node {
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1]
		}
	}
	return nil
}

func addKey(t *testing.T, mapping *yaml.Node, key string, value any) {
	t.Helper()
	var keyNode, valueNode yaml.Node
	if err := keyNode.Encode(key); err != nil {
		t.Fatal(err)
	}
	if err := valueNode.Encode(value); err != nil {
		t.Fatal(err)
	}
	mapping.Content = append(mapping.Content, &keyNode, &valueNode)
}

func unitNode(root *yaml.Node, name string) *yaml.Node {
	return valueOf(valueOf(root, "services"), name)
}

// Piège du ticket : extra_hosts sur une autre unité que celle qui fournit le
// proxy. Le fichier est signé par le serveur ; l'agent le refuse quand même.
func TestR_ADR_9_ExtraHostsIsRefusedOnAUnitThatDoesNotProvideTheProxy(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	if control := editCompose(t, compose, nil); control != compose {
		t.Fatalf("re-encoding changes the file: the variants would test the encoder\n%s", control)
	}
	for _, unit := range []string{"app", "db"} {
		for _, host := range []string{wantExtraHost, "serve:172.17.0.1"} {
			t.Run(unit+" "+host, func(t *testing.T) {
				hostile := editCompose(t, compose, func(root *yaml.Node) {
					addKey(t, unitNode(root, unit), "extra_hosts", []string{host})
				})
				if err := CheckCompose(hostile, "blog", exposedServiceID, dataDirs); !errors.Is(err, ErrComposeNotOurs) {
					t.Errorf("%v, want ErrComposeNotOurs", err)
				}
			})
		}
	}
	// L'unité du proxy n'a que la ligne fixe : une autre cible est refusée.
	proxy, proxyDirs := renderProxyCase(t, "proxy", proxyServiceID, proxyUnits(t))
	hostile := strings.Replace(proxy, wantExtraHost, "host.docker.internal:10.0.0.1", 1)
	if hostile == proxy {
		t.Fatal("the proxy file has no extra_hosts line to replace")
	}
	if err := CheckCompose(hostile, "proxy", proxyServiceID, proxyDirs); !errors.Is(err, ErrComposeNotOurs) {
		t.Errorf("proxy unit with another extra host: %v", err)
	}
}

// R-ADR-9, côté agent : un fichier signé qui place une unité ailleurs que sur
// le réseau de son service (réseau partagé, réseau d'un autre service, un
// réseau de plus, un réseau qui n'est plus external, une adresse fixe) est
// refusé. Le serviceID de l'ordre fait le nom : le fichier ne le choisit pas.
func TestR_ADR_9_AFileThatJoinsAnotherNetworkIsRefused(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	own := ProxyNetworkOf(exposedServiceID)
	variants := map[string]string{
		"shared proxy network":    strings.ReplaceAll(compose, own, brand.ProxyNetwork),
		"another service network": strings.ReplaceAll(compose, own, ProxyNetworkOf("svc_wiki")),
		"not external":            strings.Replace(compose, "external: true", "external: false", 1),
		"bridge network":          strings.ReplaceAll(compose, own, "bridge"),
		"host network":            strings.ReplaceAll(compose, own, "host"),
		"a second file-level network": editCompose(t, compose, func(root *yaml.Node) {
			addKey(t, valueOf(root, "networks"), brand.ProxyNetwork, map[string]bool{"external": true})
		}),
		"driver options": editCompose(t, compose, func(root *yaml.Node) {
			addKey(t, valueOf(valueOf(root, "networks"), own), "driver_opts", map[string]string{"com.docker.network.bridge.name": "docker0"})
		}),
		"the base joins too": editCompose(t, compose, func(root *yaml.Node) {
			addKey(t, unitNode(root, "db"), "networks", []string{"default", own})
		}),
		"app drops default": editCompose(t, compose, func(root *yaml.Node) {
			valueOf(unitNode(root, "app"), "networks").Content = valueOf(unitNode(root, "app"), "networks").Content[1:]
		}),
		"fixed address on the app": editCompose(t, compose, func(root *yaml.Node) {
			app := unitNode(root, "app")
			for index := 0; index+1 < len(app.Content); index += 2 {
				if app.Content[index].Value == "networks" {
					var address yaml.Node
					if err := address.Encode(map[string]map[string]string{own: {"ipv4_address": proxyAddress}}); err != nil {
						t.Fatal(err)
					}
					app.Content[index+1] = &address
				}
			}
		}),
	}
	for name, hostile := range variants {
		t.Run(name, func(t *testing.T) {
			if hostile == compose {
				t.Fatal("the variant changes nothing: the rendered file moved, rewrite the variant")
			}
			if err := CheckCompose(hostile, "blog", exposedServiceID, dataDirs); !errors.Is(err, ErrComposeNotOurs) {
				t.Errorf("%v, want ErrComposeNotOurs", err)
			}
		})
	}
}

// Le fichier rendu au nom d'un service et présenté pour un autre est refusé :
// le nom du réseau suit le serviceID de l'ordre.
func TestR_ADR_9_TheNetworkFollowsTheServiceOfTheOrder(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	if err := CheckCompose(compose, "blog", "svc_wiki", dataDirs); !errors.Is(err, ErrComposeNotOurs) {
		t.Errorf("a file rendered for %s accepted for svc_wiki: %v", exposedServiceID, err)
	}
}

// Critère D1 §8 : Compose accepte le fichier (le réseau external n'a pas
// besoin d'exister pour config). Là où Docker et le greffon compose sont
// présents seulement.
func TestR_ADR_9_DockerComposeConfigAcceptsTheFile(t *testing.T) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("docker absent : critère éprouvé là où Docker est présent")
	}
	if err := exec.CommandContext(t.Context(), docker, "compose", "version").Run(); err != nil { // #nosec G204 -- docker trouvé dans le PATH du test.
		t.Skip("greffon docker compose absent")
	}
	cases := map[string]func() string{
		"joined": func() string {
			compose, _ := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
			return compose
		},
		"proxy": func() string {
			compose, _ := renderProxyCase(t, "proxy", proxyServiceID, proxyUnits(t))
			return compose
		},
	}
	for name, render := range cases {
		t.Run(name, func(t *testing.T) {
			compose := render()
			dir := t.TempDir()
			path := filepath.Join(dir, "compose.yml")
			if err := os.WriteFile(path, []byte(compose), 0o600); err != nil {
				t.Fatal(err)
			}
			output, err := exec.CommandContext(t.Context(), docker, "compose", "-f", path, "config", "-q").CombinedOutput() // #nosec G204 -- chemin du TempDir du test.
			if err != nil {
				t.Fatalf("docker compose config refuses the file: %v\n%s\n%s", err, output, compose)
			}
		})
	}
}
