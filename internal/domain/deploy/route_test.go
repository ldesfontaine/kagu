package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func routed(host, path, unit string, port int) directory.Address {
	return directory.Address{ID: "adr_" + host + path, ServiceID: serviceID, Host: host, Path: path, UnitName: unit, Port: port, Kind: directory.AddressRouted}
}

func checkedAddress(host string) directory.Address {
	return directory.Address{ID: "adr_" + host, ServiceID: serviceID, Host: host, Path: "/", Kind: directory.AddressChecked}
}

func routeBench(addresses []directory.Address, runs fakeRuns) (*deploy.Service, *fakeSender) {
	sender := &fakeSender{}
	declared := nextcloud()
	if runs.folder != nil {
		if life, settles := deploy.LifeAfter(*runs.folder); settles {
			declared.Life = life
		}
	}
	services := fakeServices{service: declared, addresses: addresses}
	machines := fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	// Un agent d'aujourd'hui sait juger la santé : la route attend le filet.
	machines.status.Agent.ServiceRollbackVersion = 1
	return deploy.New(services, nil, machines, runs, nil, sender, slog.New(slog.DiscardHandler)), sender
}

// sentParams relit les paramètres du dernier ordre comme une liste de clés :
// ce que l'agent reçoit, sans passer par un type que le test supposerait.
func sentParams(t *testing.T, sender *fakeSender) map[string]json.RawMessage {
	t.Helper()
	if len(sender.sent) == 0 {
		t.Fatal("no order was sent")
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(sender.sent[len(sender.sent)-1].Params, &params); err != nil {
		t.Fatal(err)
	}
	return params
}

// R-D5-5 : l'ordre porte les adresses routed, typées, et la route que le
// serveur rend pour elles. Une adresse checked n'y est jamais (Kagu ne route
// pas ce qui est tenu ailleurs).
func TestR_D5_5_TheOrderCarriesTheRoutedAddressesTypedAndTheirRoute(t *testing.T) {
	service, sender := routeBench([]directory.Address{
		routed("cloud.example.fr", "/", "app", 80),
		routed("cloud.example.fr", "/admin", "app", 8080),
		checkedAddress("ancien.example.fr"),
	}, fakeRuns{})
	if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	params := sentParams(t, sender)
	var addresses []map[string]any
	if err := json.Unmarshal(params["addresses"], &addresses); err != nil || len(addresses) != 2 {
		t.Fatalf("addresses %s (%v): the two routed addresses, not the checked one", params["addresses"], err)
	}
	for _, address := range addresses {
		keys := make([]string, 0, len(address))
		for key := range address {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"host", "path", "port", "unit"}) {
			t.Fatalf("the typed address carries %v: nothing but host, path, unit and port, never a free text", keys)
		}
	}
	var route string
	if err := json.Unmarshal(params["route"], &route); err != nil || route == "" {
		t.Fatalf("route %s (%v)", params["route"], err)
	}
	for _, want := range []string{"cloud.example.fr", "/admin"} {
		if !strings.Contains(route, want) {
			t.Errorf("the route does not name %q:\n%s", want, route)
		}
	}
	if strings.Contains(route, "ancien.example.fr") || strings.Contains(route, "{{") || strings.Contains(route, "priority") {
		t.Fatalf("the route names a checked address, keeps a template marker or carries a priority:\n%s", route)
	}
	// Le même ordre une seconde fois : mêmes octets, quel que soit l'ordre de lecture.
	reversed, again := routeBench([]directory.Address{
		checkedAddress("ancien.example.fr"),
		routed("cloud.example.fr", "/admin", "app", 8080),
		routed("cloud.example.fr", "/", "app", 80),
	}, fakeRuns{})
	if _, err := reversed.Deploy(context.Background(), serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if string(sentParamsBytes(t, again)) != string(sentParamsBytes(t, sender)) {
		t.Fatal("the order depends on the order the addresses are read in")
	}
}

func sentParamsBytes(t *testing.T, sender *fakeSender) []byte {
	t.Helper()
	if len(sender.sent) == 0 {
		t.Fatal("no order was sent")
	}
	return sender.sent[0].Params
}

// R-D5-4 : sans adresse routed, l'ordre est celui d'aujourd'hui : ni
// `addresses` ni `route`. C'est aussi ce qui fait retirer la route à l'agent :
// un redéploiement après le retrait de l'adresse (ou un retour à une version
// sans adresse) ne dit rien de la route.
func TestR_D5_4_AnOrderWithoutRoutedAddressCarriesNoRouteKey(t *testing.T) {
	for name, runs := range map[string]fakeRuns{"déploiement": {}, "redéploiement": {folder: succeededRun()}} {
		t.Run(name, func(t *testing.T) {
			service, sender := routeBench([]directory.Address{checkedAddress("ancien.example.fr")}, runs)
			var err error
			if name == "déploiement" {
				_, err = service.Deploy(context.Background(), serviceID, nil, "", false)
			} else {
				_, err = service.Redeploy(context.Background(), serviceID, nil, "", false)
			}
			if err != nil {
				t.Fatal(err)
			}
			params := sentParams(t, sender)
			if _, found := params["addresses"]; found {
				t.Fatalf("addresses sent: %s", params["addresses"])
			}
			if _, found := params["route"]; found {
				t.Fatalf("route sent: %s", params["route"])
			}
		})
	}
}

// R-D5-5 : le serveur refuse d'envoyer ce que l'agent refuserait : une cible
// qui n'est pas une unité du service, un port hors bornes, un hôte ou un chemin
// qui n'a pas la forme d'un nom. Rien ne part.
func TestR_D5_5_ABadAddressIsRefusedBeforeAnythingIsSent(t *testing.T) {
	bad := map[string]directory.Address{
		"unité absente":      routed("cloud.example.fr", "/", "ghost", 80),
		"unité vide":         routed("cloud.example.fr", "/", "", 80),
		"port zéro":          routed("cloud.example.fr", "/", "app", 0),
		"port trop grand":    routed("cloud.example.fr", "/", "app", 65536),
		"hôte à règle":       routed("a.example.fr`) || Host(`b.example.fr", "/", "app", 80),
		"hôte à gabarit":     routed("{{.Env}}.example.fr", "/", "app", 80),
		"hôte vide":          routed("", "/", "app", 80),
		"chemin à gabarit":   routed("cloud.example.fr", "/{{x}}", "app", 80),
		"chemin sans barre":  routed("cloud.example.fr", "wiki", "app", 80),
		"chemin qui remonte": routed("cloud.example.fr", "/../x", "app", 80),
	}
	for name, address := range bad {
		t.Run(name, func(t *testing.T) {
			service, sender := routeBench([]directory.Address{address}, fakeRuns{})
			if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, deploy.ErrAddressUnroutable) {
				t.Fatalf("err %v, want %v", err, deploy.ErrAddressUnroutable)
			}
			if len(sender.sent) != 0 {
				t.Fatalf("an order was sent: %s", sender.sent[0].Params)
			}
		})
	}
	t.Run("deux fois le même couple", func(t *testing.T) {
		service, sender := routeBench([]directory.Address{routed("cloud.example.fr", "/", "app", 80), routed("cloud.example.fr", "/", "db", 5432)}, fakeRuns{})
		if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, deploy.ErrAddressUnroutable) || len(sender.sent) != 0 {
			t.Fatalf("err %v, sent %d", err, len(sender.sent))
		}
	})
}

// Ticket : un agent qui n'annonce pas le numéro de docker.deploy qui porte
// `addresses` (6 depuis ARB-104 ; « @2 » au dossier) est refusé avant l'envoi
// (deploy.agent_too_old) ; la route ne part jamais vers un agent qui ne sait
// pas la juger. Celui d'hier, à 5, compris.
func TestR_D5_5_AnAgentWithoutDockerDeploy2NeverReceivesAnAddress(t *testing.T) {
	if agentwire.DockerDeployRevision < 6 {
		t.Fatalf("docker.deploy@%d: an agent that announces it does not know addresses", agentwire.DockerDeployRevision)
	}
	sender := &fakeSender{}
	services := fakeServices{service: nextcloud(), addresses: []directory.Address{routed("cloud.example.fr", "/", "app", 80)}}
	status := activeMachine("observe,docker.deploy,docker.update")
	status.Agent.OrderKinds = machine.OrderKinds{string(agentwire.KindDockerDeploy): 5, string(agentwire.KindDockerUpdate): 5}
	service := deploy.New(services, nil, fakeMachines{status: status}, fakeRuns{}, nil, sender, slog.New(slog.DiscardHandler))
	if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); !errors.Is(err, deploy.ErrAgentTooOld) || len(sender.sent) != 0 {
		t.Fatalf("err %v, sent %d", err, len(sender.sent))
	}
}

// R-D5-4 : un premier déploiement qui porte une route part avec le filet :
// l'agent juge la santé avant de la poser. Sans route, il n'en a pas.
func TestR_D5_4_AFirstDeploymentWithARouteCarriesTheHealthWindow(t *testing.T) {
	for name, addresses := range map[string][]directory.Address{
		"avec une adresse": {routed("cloud.example.fr", "/", "app", 80)},
		"sans adresse":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			service, sender := routeBench(addresses, fakeRuns{})
			if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); err != nil {
				t.Fatal(err)
			}
			_, judged := sentParams(t, sender)["rollback"]
			if judged != (len(addresses) > 0) {
				t.Fatalf("rollback sent %v for %d addresses", judged, len(addresses))
			}
		})
	}
}

// addRouted pose une adresse routed du service du banc, directement en base
// (aucun geste ne la crée encore, PREP-T07-07 E4).
func (b *revertBench) addRouted(t *testing.T, host string) directory.Address {
	t.Helper()
	address := directory.Address{ID: "adr_" + strings.ReplaceAll(host, ".", "_"), ServiceID: b.service.ID, Host: host, Path: "/", UnitName: "app", Port: 80, Kind: directory.AddressRouted, CreatedAt: b.now}
	if err := b.db.InsertAddress(context.Background(), address); err != nil {
		t.Fatal(err)
	}
	return address
}

// R-D5-12, R-D5-4 : la route fait partie de la version du service (D2).
// L'instantané d'une version garde ses adresses ; revenir à une version sans
// adresse envoie un ordre sans route (l'agent la retire) ; revenir à une
// version qui en avait les renvoie, si le service les tient encore. Une
// adresse retirée depuis ne revient pas : un hôte passé à un autre service
// ne se reprend pas par un retour (R-D5-2).
func TestR_D5_12_TheRouteIsPartOfTheVersion(t *testing.T) {
	b := newRevertBench(t)
	digests := map[string]string{"app": revertDigest("a"), "db": revertDigest("d")}
	b.deployedWith(t, b.service, digests)
	cloud := b.addRouted(t, "cloud.example.fr")
	second := b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", digests)
	if params := revertParamsOf(t, second); len(params.Addresses) != 1 || params.Route == "" {
		t.Fatalf("the redeployment after the address carries %+v", params.Addresses)
	}
	byNumber := map[int]deploy.Release{}
	for _, release := range b.releases(t, b.service.ID) {
		byNumber[release.Number] = release
	}
	if strings.Contains(string(byNumber[1].Snapshot), `"addresses"`) || !strings.Contains(string(byNumber[2].Snapshot), "cloud.example.fr") {
		t.Fatalf("the snapshots do not freeze the addresses:\n1: %s\n2: %s", byNumber[1].Snapshot, byNumber[2].Snapshot)
	}

	t.Run("revenir à une version sans adresse retire la route", func(t *testing.T) {
		run, err := b.revert(t, b.service.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if params := revertParamsOf(t, run); len(params.Addresses) != 0 || params.Route != "" {
			t.Fatalf("the revert to a version without address carries %+v %q", params.Addresses, params.Route)
		}
		b.reportWithDigests(t, run.ID, agentwire.ActionSucceeded, "", digests)
	})
	t.Run("revenir à la version qui l'avait la renvoie", func(t *testing.T) {
		run, err := b.revert(t, b.service.ID, 2)
		if err != nil {
			t.Fatal(err)
		}
		params := revertParamsOf(t, run)
		if len(params.Addresses) != 1 || params.Addresses[0].Host != "cloud.example.fr" || params.Route == "" {
			t.Fatalf("the revert to 2 carries %+v %q", params.Addresses, params.Route)
		}
		b.reportWithDigests(t, run.ID, agentwire.ActionSucceeded, "", digests)
	})
	t.Run("une adresse retirée depuis ne revient pas", func(t *testing.T) {
		if err := b.db.DeleteAddress(context.Background(), cloud); err != nil {
			t.Fatal(err)
		}
		run, err := b.revert(t, b.service.ID, 2)
		if err != nil {
			t.Fatal(err)
		}
		if params := revertParamsOf(t, run); len(params.Addresses) != 0 || params.Route != "" {
			t.Fatalf("a removed address came back with the version: %+v", params.Addresses)
		}
	})
}

// M11 (T07-09) : une adresse qui demande le SSO quand la machine n'en a plus
// (retiré, ou deux déclarés) est refusée sous la clé du SSO, pas sous le refus
// générique d'une adresse qui ne s'écrit pas.
func TestR_D5_21_AnAddressAskingForAMissingSSONamesTheSSOInTheRefusal(t *testing.T) {
	asking := routed("wiki.example.fr", "/", "app", 80)
	asking.SSO = true
	_, err := deploy.RouteAddressesOf([]directory.Address{asking}, nil)
	if !errors.Is(err, directory.ErrAddressSSOUnavailable) || errors.Is(err, deploy.ErrAddressUnroutable) {
		t.Fatalf("err %v, want %v", err, directory.ErrAddressSSOUnavailable)
	}
	if _, err := deploy.RouteAddressesOf([]directory.Address{asking}, &directory.SSOGuard{Product: "authelia", Container: "auth-app-1"}); err != nil {
		t.Fatalf("with a SSO: %v", err)
	}
}
