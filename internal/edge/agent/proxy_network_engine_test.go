package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les bancs sur un vrai moteur de conteneurs : l'agent crée ses réseaux par
// les mêmes commandes qu'en marche (execCompose), puis le banc lance de
// vrais conteneurs et regarde. Ils ne tournent que si KAGU_TEST_DOCKER nomme
// le programme (docker, ou podman qui parle comme lui) : la CI n'a pas de
// moteur, et un banc qui créerait kagu-proxy sur une machine en marche n'a
// rien à y faire.

// engineImage : une image qui a ip, wget et httpd, fixée par son tag.
const engineImage = "docker.io/library/busybox:1.37.0"

// engineTimeout borne chaque appel au moteur, pull compris.
const engineTimeout = 2 * time.Minute

type engineBench struct {
	t       *testing.T
	program string
	compose execCompose
	// Ce que le banc a lancé, retiré à la fin, par nom.
	containers []string
	networks   []string
}

func newEngineBench(t *testing.T) *engineBench {
	t.Helper()
	program := os.Getenv("KAGU_TEST_DOCKER")
	if program == "" {
		t.Skip("KAGU_TEST_DOCKER absent : ce banc lance de vrais conteneurs (docker ou podman)")
	}
	b := &engineBench{t: t, program: program, compose: execCompose{path: program}}
	t.Cleanup(b.clean)
	return b
}

// run lance le programme et rend sa sortie ; échec : le test s'arrête.
func (b *engineBench) run(arguments ...string) string {
	b.t.Helper()
	output, err := b.try(arguments...)
	if err != nil {
		b.t.Fatalf("%s %s : %v\n%s", b.program, strings.Join(arguments, " "), err, output)
	}
	return output
}

// try ne prend pas le contexte du test : le ménage de la fin passe après
// qu'il est annulé.
func (b *engineBench) try(arguments ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), engineTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, b.program, arguments...) // #nosec G204 -- banc de test : le programme vient de KAGU_TEST_DOCKER.
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

// start lance un conteneur détaché ; extra va avant l'image.
func (b *engineBench) start(name string, extra []string, command ...string) {
	b.t.Helper()
	b.containers = append(b.containers, name)
	arguments := append([]string{"run", "--detach", "--name", name}, extra...)
	b.run(append(append(arguments, engineImage), command...)...)
}

func (b *engineBench) exec(name string, command ...string) (string, error) {
	return b.try(append([]string{"exec", name}, command...)...)
}

// addressOn rend l'adresse IPv4 d'un conteneur sur un réseau.
func (b *engineBench) addressOn(name, network string) string {
	b.t.Helper()
	return b.run("inspect", "--format", `{{(index .NetworkSettings.Networks "`+network+`").IPAddress}}`, name)
}

// members rend les conteneurs d'un réseau, par nom, triés.
func (b *engineBench) members(network string) []string {
	b.t.Helper()
	names := strings.Fields(b.run("ps", "--all", "--filter", "network="+network, "--format", "{{.Names}}"))
	slices.Sort(names)
	return names
}

func (b *engineBench) clean() {
	// kill d'abord : sleep et httpd, premiers processus, ignorent SIGTERM.
	for _, name := range b.containers {
		_, _ = b.try("kill", name)
		_, _ = b.try("rm", "--force", name)
	}
	for _, network := range slices.Backward(b.networks) {
		_, _ = b.try("network", "rm", network)
	}
}

// createSeat crée kagu-proxy comme l'agent le crée ; un kagu-proxy déjà là
// arrête le banc : il n'est pas à lui.
func (b *engineBench) createSeat() {
	b.t.Helper()
	if _, err := b.try("network", "inspect", brand.ProxyNetwork); err == nil {
		b.t.Fatalf("%s existe déjà sur ce moteur : le banc ne le touche pas", brand.ProxyNetwork)
	}
	b.networks = append(b.networks, brand.ProxyNetwork)
	if lines, err := b.compose.CreateProxyNetwork(b.t.Context()); err != nil {
		b.t.Fatalf("kagu-proxy : %v %v", err, lines)
	}
}

// R-D5-18 : proxy arrêté (ici : jamais lancé), vingt conteneurs lancés sur
// kagu-proxy n'ont jamais l'adresse du proxy : la plage dynamique ne
// l'atteint pas.
func TestR_D5_18_TwentyContainersOnTheProxyNetworkNeverGetItsAddress(t *testing.T) {
	b := newEngineBench(t)
	b.createSeat()
	dynamic := strings.TrimSuffix(agentwire.ProxySeatRange, "128/25")
	for index := range 20 {
		name := fmt.Sprintf("kagu-t-seat-%02d", index)
		b.start(name, []string{"--network", brand.ProxyNetwork}, "sleep", "300")
		address := b.addressOn(name, brand.ProxyNetwork)
		if address == agentwire.ProxySeatAddress {
			t.Fatalf("%s a reçu l'adresse du proxy %s", name, address)
		}
		last := strings.TrimPrefix(address, dynamic)
		if last == address || len(last) < 3 || last < "128" {
			t.Fatalf("%s a reçu %s, hors de la plage dynamique %s", name, address, agentwire.ProxySeatRange)
		}
	}
}

// exposedBench : kagu-proxy et le proxy à son adresse fixe, deux services
// exposés A et B, chacun sur son réseau créé par l'agent, le proxy relié
// aux deux comme après leur santé. A et B servent HTTP sur 8080.
func exposedBench(t *testing.T) *engineBench {
	t.Helper()
	b := newEngineBench(t)
	b.createSeat()
	const proxyProject = "kagu-t-socle"
	b.start("kagu-t-proxy", []string{
		"--network", brand.ProxyNetwork, "--ip", agentwire.ProxySeatAddress,
		"--label", composeProjectLabel + "=" + proxyProject, "--label", composeServiceLabel + "=" + agentwire.ProxySeatUnit,
	}, "sleep", "300")
	for service, subnet := range map[string]string{"svc_kta": "172.29.250.0/28", "svc_ktb": "172.29.250.16/28"} {
		network := agentwire.ProxyNetworkOf(service)
		b.networks = append(b.networks, network)
		if lines, err := b.compose.CreateServiceNetwork(t.Context(), service, subnet); err != nil {
			t.Fatalf("%s : %v %v", network, err, lines)
		}
		// Une page à servir : sans elle httpd rend 404, et wget échouerait
		// aussi pour qui joint le port.
		b.start("kagu-t-"+service, []string{"--network", network}, "sh", "-c", "mkdir /www && echo ok > /www/index.html && exec httpd -f -p 8080 -h /www")
		if lines, err := b.compose.LinkProxy(t.Context(), network, proxyProject); err != nil {
			t.Fatalf("relier le proxy à %s : %v %v", network, err, lines)
		}
	}
	return b
}

// fetch dit si from joint le port 8080 de to (à son adresse sur network).
func (b *engineBench) fetch(from, to, network string) bool {
	_, err := b.exec(from, "wget", "-q", "-T", "3", "-O", "/dev/null", "http://"+b.addressOn(to, network)+":8080/")
	return err == nil
}

// R-ADR-9 : deux services exposés ne se voient pas : A ne joint pas le port
// de B ; chaque réseau kagu-proxy-<id> n'a que deux membres, l'unité et le
// proxy. Le proxy, lui, joint les deux.
func TestR_ADR_9_TwoExposedServicesDoNotSeeEachOther(t *testing.T) {
	b := exposedBench(t)
	a, bNet := agentwire.ProxyNetworkOf("svc_kta"), agentwire.ProxyNetworkOf("svc_ktb")
	if b.fetch("kagu-t-svc_kta", "kagu-t-svc_ktb", bNet) {
		t.Fatal("A joint le port de B")
	}
	if b.fetch("kagu-t-svc_ktb", "kagu-t-svc_kta", a) {
		t.Fatal("B joint le port de A")
	}
	if !b.fetch("kagu-t-proxy", "kagu-t-svc_kta", a) || !b.fetch("kagu-t-proxy", "kagu-t-svc_ktb", bNet) {
		t.Fatalf("le proxy ne joint pas les deux services : membres %q %q", b.members(a), b.members(bNet))
	}
	for network, unit := range map[string]string{a: "kagu-t-svc_kta", bNet: "kagu-t-svc_ktb"} {
		if got, want := b.members(network), []string{"kagu-t-proxy", unit}; !slices.Equal(got, want) {
			t.Errorf("%s : membres %q, voulu %q", network, got, want)
		}
	}
}

// R-D5-15 : relié à des réseaux de services, le proxy n'a qu'une route par
// défaut, par la passerelle de kagu-proxy ; délié puis réseau retiré, il ne
// reste rien.
func TestR_D5_15_TheProxyKeepsOneDefaultRouteThroughItsOwnNetwork(t *testing.T) {
	b := exposedBench(t)
	routes, err := b.exec("kagu-t-proxy", "ip", "-4", "route")
	if err != nil {
		t.Fatalf("ip route : %v\n%s", err, routes)
	}
	var defaults []string
	for line := range strings.Lines(routes) {
		if strings.HasPrefix(line, "default ") {
			defaults = append(defaults, strings.TrimSpace(line))
		}
	}
	if len(defaults) != 1 || !strings.HasPrefix(defaults[0], "default via "+agentwire.ProxySeatGateway+" ") {
		t.Fatalf("routes par défaut du proxy %q :\n%s", defaults, routes)
	}
	network := agentwire.ProxyNetworkOf("svc_kta")
	if _, err := b.compose.UnlinkProxy(t.Context(), network, "kagu-t-socle"); err != nil {
		t.Fatal(err)
	}
	b.run("rm", "--force", "kagu-t-svc_kta")
	if _, err := b.compose.RemoveServiceNetwork(t.Context(), "svc_kta"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.try("network", "inspect", network); err == nil {
		t.Fatalf("%s est resté", network)
	}
}

// R-D5-15, piège 3 : une plage déjà prise par un réseau posé à la main (le
// Traefik de l'opérateur) : le moteur refuse la création, l'agent le dit.
func TestR_D5_15_ARangeTakenByAnotherNetworkIsRefused(t *testing.T) {
	b := newEngineBench(t)
	b.networks = append(b.networks, "kagu-t-operator-edge", agentwire.ProxyNetworkOf("svc_ktc"))
	b.run("network", "create", "--subnet", "172.29.251.0/24", "kagu-t-operator-edge")
	if _, err := b.compose.CreateServiceNetwork(context.Background(), "svc_ktc", "172.29.251.0/28"); err == nil {
		t.Fatal("une plage prise a été acceptée")
	}
}
