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
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-D5-15 : la /28 du réseau d'un service se tire dans la plage réservée de
// la machine, la première qu'aucun service ne tient, jamais sur kagu-proxy ;
// plus de place, plus de /28.
func TestR_D5_15_TheServerDrawsTheFirstFree28OfTheMachineRange(t *testing.T) {
	cases := []struct {
		name, servicesRange string
		taken               []string
		want                string
	}{
		{"plage neuve", "172.29.0.0/16", nil, "172.29.0.0/28"},
		{"la première prise", "172.29.0.0/16", []string{"172.29.0.0/28"}, "172.29.0.16/28"},
		{"un trou se reprend", "172.29.0.0/16", []string{"172.29.0.0/28", "172.29.0.32/28"}, "172.29.0.16/28"},
		{"plage écrite non masquée", "172.29.0.7/24", nil, "172.29.0.0/28"},
		{"une /28 seule", "10.20.0.0/28", nil, "10.20.0.0/28"},
	}
	for _, c := range cases {
		got, err := deploy.DrawProxySubnet(c.servicesRange, c.taken)
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
}

// R-D5-15 : une plage pleine, illisible, publique, plus étroite qu'une /28
// ou qui n'est que kagu-proxy ne donne rien : address.proxy_range_full.
func TestR_D5_15_ARangeWithoutFree28IsFull(t *testing.T) {
	full := []string{"172.29.0.0/28", "172.29.0.16/28", "172.29.0.32/28", "172.29.0.48/28"}
	for name, c := range map[string]struct {
		servicesRange string
		taken         []string
	}{
		"quatre /28 prises sur une /26": {"172.29.0.0/26", full},
		"plage illisible":               {"172.29.0.0", nil},
		"plus étroite qu'une /28":       {"172.29.0.0/29", nil},
		"IPv6":                          {"fd00::/64", nil},
		"publique":                      {"198.51.100.0/24", nil},
		"vide":                          {"", nil},
		"kagu-proxy elle-même":          {agentwire.ProxySeatSubnet, nil},
	} {
		got, err := deploy.DrawProxySubnet(c.servicesRange, c.taken)
		if key, _ := refusal.KeyOf(err); !errors.Is(err, directory.ErrProxyRangeFull) || key != "address.proxy_range_full" || got != "" {
			t.Errorf("%s: %q %v (key %q)", name, got, err, key)
		}
	}
}

// exposed : nextcloud dont l'unité app rejoint le réseau du proxy et dont
// TRUSTED_PROXIES vaut ${proxy_subnet}, comme le modèle de Nextcloud.
func exposed() directory.Service {
	service := nextcloud()
	service.Units[0] = withUnitFields(service.Units[0], unitFields{Env: map[string]string{"TRUSTED_PROXIES": directory.MarkerProxySubnet}})
	service.Units[0].JoinProxy = true
	return service
}

func subnetBench(services fakeServices) (*deploy.Service, *fakeDeclarations, *fakeSender) {
	declarations, sender := &fakeDeclarations{}, &fakeSender{}
	machines := fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	return deploy.New(services, declarations, machines, fakeRuns{}, nil, nil, sender, slog.New(slog.DiscardHandler)), declarations, sender
}

func sentDockerParams(t *testing.T, sender *fakeSender) agentwire.DockerParams {
	t.Helper()
	if len(sender.sent) != 1 {
		t.Fatalf("%d orders sent", len(sender.sent))
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(sender.sent[0].Params, &params); err != nil {
		t.Fatal(err)
	}
	return params
}

// R-D5-15 : le plan tire la /28 avant le rendu, qui la cite ; le geste la
// garde, puis l'ordre la porte. Le fichier ne porte aucun « $ » et l'agent
// l'accepte avec elle.
func TestR_D5_15_TheDrawn28IsRenderedHeldAndCarriedByTheOrder(t *testing.T) {
	ctx := context.Background()
	service, declarations, sender := subnetBench(fakeServices{service: exposed(), takenSubnets: []string{"172.29.0.0/28"}})
	plan, err := service.Plan(ctx, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Service.ProxySubnet != "172.29.0.16/28" || !strings.Contains(plan.Compose, `TRUSTED_PROXIES: "172.29.0.16/28"`) {
		t.Fatalf("plan subnet %q:\n%s", plan.Service.ProxySubnet, plan.Compose)
	}
	if len(declarations.heldSubnets) != 0 {
		t.Fatalf("the plan wrote %v: it only shows the draw", declarations.heldSubnets)
	}
	if _, err := service.Deploy(ctx, serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(declarations.heldSubnets, []string{serviceID + " 172.29.0.16/28"}) {
		t.Fatalf("held %v", declarations.heldSubnets)
	}
	params := sentDockerParams(t, sender)
	if params.ProxySubnet != "172.29.0.16/28" || strings.ContainsRune(params.Compose, '$') {
		t.Fatalf("order subnet %q, compose:\n%s", params.ProxySubnet, params.Compose)
	}
	if err := agentwire.CheckOrderProxySubnet(params); err != nil {
		t.Fatalf("the agent refuses the order: %v", err)
	}
}

// Une /28 gardée ne se tire plus : le service garde la sienne, le fichier
// rendu ne change pas d'un déploiement à l'autre.
func TestR_D5_15_AHeld28IsKept(t *testing.T) {
	held := exposed()
	held.ProxySubnet = "172.29.4.32/28"
	service, _, sender := subnetBench(fakeServices{service: held})
	if _, err := service.Deploy(context.Background(), serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if params := sentDockerParams(t, sender); params.ProxySubnet != held.ProxySubnet || !strings.Contains(params.Compose, `TRUSTED_PROXIES: "172.29.4.32/28"`) {
		t.Fatalf("order subnet %q:\n%s", params.ProxySubnet, params.Compose)
	}
}

// R-D5-15 : plus de /28 libre, refus avant tout ordre : rien n'est gardé,
// rien ne se fige, rien ne part.
func TestR_D5_15_AFullRangeIsRefusedBeforeAnyOrder(t *testing.T) {
	ctx := context.Background()
	full := fakeServices{service: wordpress(), servicesRange: "172.29.0.0/26", takenSubnets: []string{"172.29.0.0/28", "172.29.0.16/28", "172.29.0.32/28", "172.29.0.48/28"}}
	full.service.Units[0].JoinProxy = true
	service, declarations, sender := subnetBench(full)
	if _, err := service.Plan(ctx, serviceID); !errors.Is(err, directory.ErrProxyRangeFull) {
		t.Fatalf("plan: %v", err)
	}
	if _, err := service.Deploy(ctx, serviceID, nil, "", false); !errors.Is(err, directory.ErrProxyRangeFull) {
		t.Fatalf("deploy: %v", err)
	}
	if len(sender.sent) != 0 || len(declarations.heldSubnets) != 0 || len(declarations.managed) != 0 {
		t.Fatalf("sent %d, held %v, managed %v", len(sender.sent), declarations.heldSubnets, declarations.managed)
	}
}

// R-ADR-9 : un service dont aucune unité ne rejoint le réseau du proxy n'a
// pas de /28 : rien n'est tiré, l'ordre n'en porte pas, et ${proxy_subnet}
// reste sans valeur.
func TestR_ADR_9_AServiceThatJoinsNothingHasNo28(t *testing.T) {
	ctx := context.Background()
	service, declarations, sender := subnetBench(fakeServices{service: nextcloud()})
	if _, err := service.Deploy(ctx, serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if params := sentDockerParams(t, sender); params.ProxySubnet != "" || len(declarations.heldSubnets) != 0 {
		t.Fatalf("order subnet %q, held %v", params.ProxySubnet, declarations.heldSubnets)
	}
	marked := exposed()
	marked.Units[0].JoinProxy = false
	if _, _, err := deploy.Render(marked, ""); !errors.Is(err, deploy.ErrEnvMarkerUnknown) {
		t.Fatalf("${proxy_subnet} without a joining unit: %v", err)
	}
}
