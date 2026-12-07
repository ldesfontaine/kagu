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
// qui rejoint le réseau de son service. La forme de l'unité du proxy vient avec
// T07-01. Les dorés de testdata/compose/proxy/ s'écrivent
// avec -update quand le code existe, puis se relisent ligne à ligne.

const (
	exposedServiceID = "svc_blog"
	proxyAddress     = "172.31.255.2"
	wantExtraHost    = "host.docker.internal:host-gateway"
	proxyGoldenDir   = "testdata/compose/proxy"
)

// exposedUnits : une application qui porte une adresse, et sa base, qui reste
// sur le réseau par défaut du service (D5 §92).
func exposedUnits(t *testing.T) []ComposeUnit {
	t.Helper()
	app := ComposeUnit{Name: "app", Image: "ghost:5.96.0", Ports: []string{"2368"}, DataMounts: []ComposeMount{{Dir: "app", Path: "/var/lib/ghost/content"}}, JoinProxy: true}
	return []ComposeUnit{app, {Name: "db", Image: "mariadb:11.4"}}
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
	if err := CheckCompose(compose, "blog", exposedServiceID, dataDirs, nil); err != nil {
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

// Une unité sans le champ n'écrit ni réseau ni extra_hosts : les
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

// Piège du ticket : extra_hosts, une adresse fixe ou la place du proxy sur
// n'importe quelle unité. Le fichier est signé par le serveur ; l'agent le
// refuse quand même (ARB-63).
func TestR_ADR_9_ExtraHostsIsRefusedOnEveryUnit(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	if control := editCompose(t, compose, nil); control != compose {
		t.Fatalf("re-encoding changes the file: the variants would test the encoder\n%s", control)
	}
	for _, unit := range []string{"app", "db"} {
		for _, host := range []string{wantExtraHost, "serve:192.0.2.1"} {
			t.Run(unit+" "+host, func(t *testing.T) {
				hostile := editCompose(t, compose, func(root *yaml.Node) {
					addKey(t, unitNode(root, unit), "extra_hosts", []string{host})
				})
				if err := CheckCompose(hostile, "blog", exposedServiceID, dataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
					t.Errorf("%v, want ErrComposeNotOurs", err)
				}
			})
		}
	}
	t.Run("app alone on the shared network at the reserved address", func(t *testing.T) {
		hostile := editCompose(t, compose, func(root *yaml.Node) {
			app := unitNode(root, "app")
			var seat yaml.Node
			if err := seat.Encode(map[string]map[string]string{brand.ProxyNetwork: {"ipv4_address": proxyAddress}}); err != nil {
				t.Fatal(err)
			}
			*valueOf(app, "networks") = seat
			addKey(t, app, "extra_hosts", []string{wantExtraHost})
		})
		if err := CheckCompose(hostile, "blog", exposedServiceID, dataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
			t.Errorf("%v, want ErrComposeNotOurs", err)
		}
	})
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
			if err := CheckCompose(hostile, "blog", exposedServiceID, dataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
				t.Errorf("%v, want ErrComposeNotOurs", err)
			}
		})
	}
}

// Le fichier rendu au nom d'un service et présenté pour un autre est refusé :
// le nom du réseau suit le serviceID de l'ordre.
func TestR_ADR_9_TheNetworkFollowsTheServiceOfTheOrder(t *testing.T) {
	compose, dataDirs := renderProxyCase(t, "blog", exposedServiceID, exposedUnits(t))
	if err := CheckCompose(compose, "blog", "svc_wiki", dataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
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
