package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	routeSubnet    = "172.29.0.16/28"
	serviceNetwork = "kagu-proxy-svc_1"
)

// joinedCompose : le fichier de svc_1 dont l'unité app rejoint son réseau
// avec le proxy.
var joinedCompose = func() string {
	compose, _, err := agentwire.RenderCompose("nextcloud", "svc_1", []agentwire.ComposeUnit{
		{Name: "app", Image: "nextcloud:29.0.5", Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/lib/app"}}, JoinProxy: true},
		{Name: "db", Image: "postgres:16.4"},
	})
	if err != nil {
		panic(err)
	}
	return string(compose)
}()

// exposedUpgrade : la montée du banc, exposée : l'unité app rejoint son
// réseau, l'ordre porte sa /28, ses adresses et sa route.
func (b *safetyBench) exposedUpgrade(t *testing.T) dockerJob {
	t.Helper()
	job := b.routedUpgrade(t, routeAddresses)
	job.params.Compose, job.params.ProxySubnet = joinedCompose, routeSubnet
	// Le premier déploiement du banc est passé : seuls comptent les appels
	// de cet ordre.
	b.compose.proxyLinks = nil
	return job
}

func (b *safetyBench) linkedNote(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(b.routesDir(), routeMarkerName))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// R-D5-15 : le réseau du service, interne sur sa /28, existe avant up ; le
// proxy n'y est relié qu'après la santé, avec la route, et la note de
// routes/ le dit.
func TestR_D5_15_TheServiceNetworkComesBeforeUpAndTheProxyAfterTheHealth(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	b.healthyAfter()
	if _, err := b.tools.deployAndJudge(context.Background(), b.exposedUpgrade(t)); err != nil {
		t.Fatalf("update: %v", err)
	}
	want := []string{"create " + serviceNetwork, "up nextcloud", "connect " + serviceNetwork + " " + seatProject}
	if !slices.Equal(b.compose.proxyLinks, want) {
		t.Fatalf("docker calls %q, want %q", b.compose.proxyLinks, want)
	}
	if !slices.Equal(b.compose.serviceNetworks, []string{"svc_1 " + routeSubnet}) {
		t.Fatalf("networks %q", b.compose.serviceNetworks)
	}
	if note := b.linkedNote(t); note != serviceNetwork+"\n" {
		t.Fatalf("note %q", note)
	}
}

// R-D5-15 : santé mauvaise, pas de route, et le proxy n'est pas relié.
func TestR_D5_15_ABadHealthLinksNoProxy(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	b.unhealthyNow()
	if _, err := b.tools.deployAndJudge(context.Background(), b.exposedUpgrade(t)); err == nil {
		t.Fatal("an unhealthy update succeeded")
	}
	for _, call := range b.compose.proxyLinks {
		if strings.HasPrefix(call, "connect ") {
			t.Fatalf("the proxy was linked to an unhealthy service: %q", b.compose.proxyLinks)
		}
	}
	if note := b.linkedNote(t); note != "" {
		t.Fatalf("note %q", note)
	}
}

// R-D5-15, piège 3 : une plage déjà prise sur la machine (le réseau d'un
// Traefik posé à la main sur 172.29.0.0/24, par exemple) : Docker refuse la
// création, rien n'est lancé, l'ordre échoue avec la sortie de Docker.
func TestR_D5_15_ATakenRangeStartsNothing(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	b.compose.serviceNetworkErr = errors.New("Error response from daemon: invalid pool request: Pool overlaps with other one on this address space")
	_, err := b.tools.deployAndJudge(context.Background(), b.exposedUpgrade(t))
	var failed *orderError
	if !errors.As(err, &failed) || failed.reason != agentwire.ReasonComposeFailed {
		t.Fatalf("update: %v", err)
	}
	if len(b.compose.upDirs) != 0 {
		t.Fatalf("Compose ran on a missing network: %q", b.compose.upDirs)
	}
}

// R-D5-15 : retirer ou purger le service délie le proxy, retire la ligne de
// la note, puis le réseau ; les autres lignes restent.
func TestR_D5_15_RemovingTheServiceUnlinksTheProxyThenRemovesItsNetwork(t *testing.T) {
	for _, kind := range []agentwire.Kind{agentwire.KindDockerRemove, agentwire.KindDockerPurge} {
		t.Run(string(kind), func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			b.compose.proxyLinks = nil
			note := filepath.Join(b.routesDir(), routeMarkerName)
			if err := os.WriteFile(note, []byte(serviceNetwork+"\nkagu-proxy-svc_2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := b.tools.runServiceGesture(context.Background(), b.removeOrder(kind)); err != nil {
				t.Fatalf("remove: %v", err)
			}
			want := []string{"disconnect " + serviceNetwork + " " + seatProject, "rm " + serviceNetwork}
			if !slices.Equal(b.compose.proxyLinks, want) {
				t.Fatalf("docker calls %q, want %q", b.compose.proxyLinks, want)
			}
			if got := b.linkedNote(t); got != "kagu-proxy-svc_2\n" {
				t.Fatalf("note %q", got)
			}
		})
	}
}

// R-D5-15 : une adresse retirée (l'ordre sans route) délie le proxy ; le
// réseau reste, l'unité le rejoint toujours.
func TestR_D5_15_AnOrderWithoutRouteUnlinksTheProxy(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	if err := os.WriteFile(filepath.Join(b.routesDir(), routeMarkerName), []byte(serviceNetwork+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.healthyAfter()
	job := b.exposedUpgrade(t)
	job.params.Addresses, job.params.Route = nil, ""
	if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
		t.Fatalf("update: %v", err)
	}
	want := []string{"create " + serviceNetwork, "up nextcloud", "disconnect " + serviceNetwork + " " + seatProject}
	if !slices.Equal(b.compose.proxyLinks, want) {
		t.Fatalf("docker calls %q, want %q", b.compose.proxyLinks, want)
	}
	if note := b.linkedNote(t); note != "" {
		t.Fatalf("note %q", note)
	}
}

// R-D5-15 : le proxy redéployé (conteneur neuf, sur kagu-proxy seul) est
// relié de nouveau à chaque réseau noté ; une ligne qui n'est pas le nom d'un
// réseau de service ne le relie nulle part.
func TestR_D5_15_TheProxyRedeploymentRelinksEveryNotedNetwork(t *testing.T) {
	b := newSafetyBench(t)
	b.healthyAfter()
	proxy := dockerJob{
		params: agentwire.DockerParams{ServiceID: "svc_proxy", Project: seatProject, Folder: seatFolder, Compose: seatCompose(t, seatProject, "svc_proxy")},
		root:   b.root, claimsSeat: true, trail: &deployTrail{},
	}
	if _, err := b.tools.deployAndJudge(context.Background(), proxy); err != nil {
		t.Fatalf("deploy the proxy: %v", err)
	}
	note := "kagu-proxy-svc_2\n" + serviceNetwork + "\nbridge\nkagu-proxy\nkagu-proxy-../x\nkagu-proxy-svc_2\n"
	if err := os.WriteFile(filepath.Join(b.routesDir(), routeMarkerName), []byte(note), 0o644); err != nil {
		t.Fatal(err)
	}
	b.compose.proxyLinks = nil
	proxy.update = true
	if _, err := b.tools.deployAndJudge(context.Background(), proxy); err != nil {
		t.Fatalf("redeploy the proxy: %v", err)
	}
	want := []string{"up " + seatProject, "connect kagu-proxy-svc_2 " + seatProject, "connect " + serviceNetwork + " " + seatProject}
	if !slices.Equal(b.compose.proxyLinks, want) {
		t.Fatalf("docker calls %q, want %q", b.compose.proxyLinks, want)
	}
}

// R-ADR-9 : l'agent refuse un ordre dont la plage ne va pas avec le fichier,
// avant toute écriture.
func TestR_ADR_9_TheAgentRefusesASubnetThatDoesNotMatchTheFile(t *testing.T) {
	for name, change := range map[string]func(*agentwire.DockerParams){
		"unité sans plage":   func(p *agentwire.DockerParams) { p.ProxySubnet = "" },
		"plage sans unité":   func(p *agentwire.DockerParams) { p.Compose = newerCompose },
		"plage publique":     func(p *agentwire.DockerParams) { p.ProxySubnet = "198.51.100.0/28" },
		"plage du proxy":     func(p *agentwire.DockerParams) { p.ProxySubnet = "172.31.255.0/28" },
		"argument glissé":    func(p *agentwire.DockerParams) { p.ProxySubnet = routeSubnet + " --gateway=192.0.2.1" },
		"plage trop étendue": func(p *agentwire.DockerParams) { p.ProxySubnet = "172.29.0.0/16" },
	} {
		t.Run(name, func(t *testing.T) {
			params := agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: joinedCompose, DataDirs: []string{"app"}, ProxySubnet: routeSubnet}
			change(&params)
			if isDeployable(params) {
				t.Fatal("accepted")
			}
		})
	}
	if !isDeployable(agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: joinedCompose, DataDirs: []string{"app"}, ProxySubnet: routeSubnet}) {
		t.Fatal("the right order is refused")
	}
}

// R-D5-15 : le réseau d'un service est créé interne (aucune passerelle : la
// seule route par défaut du proxy reste celle de kagu-proxy), sur la /28 de
// l'ordre, avec le label qui le dit à l'agent ; un réseau déjà là sous ce
// label n'est pas recréé.
func TestR_D5_15_TheServiceNetworkIsInternalOnItsSubnet(t *testing.T) {
	program := fakeDocker(t, "")
	compose := execCompose{path: program}
	if _, err := compose.CreateServiceNetwork(context.Background(), "svc_1", routeSubnet); err != nil {
		t.Fatal(err)
	}
	want := "network\ncreate\n--driver\nbridge\n--internal\n--subnet\n" + routeSubnet + "\n--label\nkagu.proxy-network=svc_1\n" + serviceNetwork + "\n"
	if got := readNote(t, program, "args"); got != want {
		t.Fatalf("arguments %q, want %q", got, want)
	}

	held := fakeDocker(t, `case " $* " in *" network ls "*) echo 0123abcd;; esac`)
	if _, err := (execCompose{path: held}).CreateServiceNetwork(context.Background(), "svc_1", routeSubnet); err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, held, "args"); !strings.HasPrefix(got, "network\nls\n") || !strings.Contains(got, "label=kagu.proxy-network=svc_1\n") {
		t.Fatalf("an existing network was created again: %q", got)
	}
}

// R-D5-15 : le proxy se relie par l'identifiant de son conteneur, celui de
// l'unité « proxy » de son projet ; déjà relié, rien ; délié seulement s'il
// y est.
func TestR_D5_15_TheProxyIsLinkedByItsContainer(t *testing.T) {
	const id = "0123456789ab"
	// Le conteneur du proxy existe ; il n'est sur aucun réseau de service.
	unlinked := `case " $* " in *" ps "*" network="*) ;; *" ps "*) echo ` + id + `;; esac`
	program := fakeDocker(t, unlinked)
	if _, err := (execCompose{path: program}).LinkProxy(context.Background(), serviceNetwork, seatProject); err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, program, "args"); got != "network\nconnect\n"+serviceNetwork+"\n"+id+"\n" {
		t.Fatalf("arguments %q", got)
	}
	if _, err := (execCompose{path: program}).UnlinkProxy(context.Background(), serviceNetwork, seatProject); err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, program, "args"); strings.Contains(got, "disconnect") {
		t.Fatalf("a proxy not on the network was unlinked: %q", got)
	}

	linked := fakeDocker(t, `case " $* " in *" ps "*) echo `+id+`;; esac`)
	if _, err := (execCompose{path: linked}).LinkProxy(context.Background(), serviceNetwork, seatProject); err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, linked, "args"); strings.Contains(got, "connect") {
		t.Fatalf("a linked proxy was linked again: %q", got)
	}
	if _, err := (execCompose{path: linked}).UnlinkProxy(context.Background(), serviceNetwork, seatProject); err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, linked, "args"); got != "network\ndisconnect\n"+serviceNetwork+"\n"+id+"\n" {
		t.Fatalf("arguments %q", got)
	}

	// Ce que ps rend et qui n'est pas un identifiant ne part pas en argument.
	odd := fakeDocker(t, `case " $* " in *" ps "*" network="*) ;; *" ps "*) echo -- --help;; esac`)
	if _, err := (execCompose{path: odd}).LinkProxy(context.Background(), serviceNetwork, seatProject); err != nil {
		t.Fatal(err)
	}
	if got := readNote(t, odd, "args"); strings.Contains(got, "connect") {
		t.Fatalf("a strange answer reached docker network connect: %q", got)
	}
}
