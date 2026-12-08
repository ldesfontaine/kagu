package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	seatFolder  = "socle/proxy-production"
	seatProject = "socle_proxy-production"
)

// seatCompose rend le fichier d'un service dont l'unité « proxy » réclame la
// place.
func seatCompose(t *testing.T, project, serviceID string) string {
	t.Helper()
	compose, _, err := agentwire.RenderCompose(project, serviceID, []agentwire.ComposeUnit{
		{Name: agentwire.ProxySeatUnit, Image: "docker.io/library/traefik:v3.5.3", Ports: []string{"80:80"}, ProxySeat: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(compose)
}

func seatOrder(t *testing.T, folder, serviceID, compose string) (dockerJob, *agentwire.ActionResult) {
	t.Helper()
	params, err := json.Marshal(agentwire.DockerParams{ServiceID: serviceID, Project: agentwire.ComposeProjectOf(folder), Folder: folder, Compose: compose})
	if err != nil {
		t.Fatal(err)
	}
	return readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: "run_1", Kind: agentwire.KindDockerDeploy, Params: params}), "/srv/workspace", false)
}

func seatBench(t *testing.T) *dockerBench {
	t.Helper()
	b := newDockerBench(t)
	state, err := os.OpenRoot(cleanTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	b.tools.stateDir = state
	return b
}

// R-D5-15 : un ordre signé pour un service ordinaire (svc_blog/app) qui porte
// l'adresse fixe ou extra_hosts est refusé bad_order.
func TestR_D5_15_AnOrdinaryServiceDoesNotTakeTheProxySeat(t *testing.T) {
	ordinary := "blog/app-production"
	project := agentwire.ComposeProjectOf(ordinary)
	onTheNetwork := seatCompose(t, project, "svc_blog")
	onlyHosts := strings.Replace(composeFor(project), "    restart: unless-stopped\n", "    restart: unless-stopped\n    extra_hosts:\n      - \"host.docker.internal:host-gateway\"\n", 1)
	for name, compose := range map[string]string{
		"ipv4_address (la carte kagu-proxy)": onTheNetwork,
		"extra_hosts seul":                   onlyHosts,
	} {
		t.Run(name, func(t *testing.T) {
			_, refused := seatOrder(t, ordinary, "svc_blog", compose)
			if refused == nil || refused.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("an ordinary service took the seat: %+v", refused)
			}
		})
	}
	t.Run("le proxy du socle la réclame", func(t *testing.T) {
		job, refused := seatOrder(t, seatFolder, "svc_proxy", seatCompose(t, seatProject, "svc_proxy"))
		if refused != nil || !job.claimsSeat {
			t.Fatalf("the proxy of the base is refused: %+v claims %v", refused, job.claimsSeat)
		}
	})
	t.Run("une autre unité que proxy ne la réclame pas", func(t *testing.T) {
		_, _, err := agentwire.RenderCompose(seatProject, "svc_proxy", []agentwire.ComposeUnit{{Name: "other", Image: "alpine:3.20.3", ProxySeat: true}})
		if !errors.Is(err, agentwire.ErrComposeProxySeat) {
			t.Fatalf("render: %v", err)
		}
	})
}

// L'agent juge la place sur ce qu'il tient : kagu-proxy est créé une fois,
// pour le service qui l'a demandé en premier ; un autre service du socle ne la
// reçoit pas, même si son ordre est bien formé.
func TestR_D5_15_TheAgentJudgesTheSeatOnWhatItHolds(t *testing.T) {
	b := seatBench(t)
	if !b.tools.seatIsFree("svc_proxy") {
		t.Fatal("a fresh machine refuses the first proxy")
	}
	if _, err := b.tools.holdProxySeat(context.Background(), "svc_proxy", seatFolder); err != nil || b.compose.networks != 1 {
		t.Fatalf("first deploy: err %v, networks created %d", err, b.compose.networks)
	}
	if _, err := b.tools.holdProxySeat(context.Background(), "svc_proxy", seatFolder); err != nil || b.compose.networks != 1 {
		t.Fatalf("second deploy created it again: err %v, networks created %d", err, b.compose.networks)
	}
	if !b.tools.seatIsFree("svc_proxy") {
		t.Error("the holder lost its seat")
	}
	if b.tools.seatIsFree("svc_other") {
		t.Error("another service of the base took the seat")
	}
}

// Une création qui échoue ne laisse pas de note : le réseau d'un autre n'est
// pas à l'agent.
func TestR_D5_15_ANetworkTheAgentDidNotCreateIsNotItsSeat(t *testing.T) {
	b := seatBench(t)
	b.compose.networkErr = errors.New("network with name kagu-proxy already exists")
	if _, err := b.tools.holdProxySeat(context.Background(), "svc_proxy", seatFolder); err == nil {
		t.Fatal("the seat was held on a network the agent did not create")
	}
	if _, held, err := b.tools.loadProxySeat(); err != nil || held {
		t.Fatalf("a failed creation left a note: held %v, err %v", held, err)
	}
}

// R-D5-15 : la place est rejugée au moment d'écrire la note ; deux ordres
// acceptés place libre ne créent qu'un réseau.
func TestR_D5_15_TheSeatIsRejudgedWhenTheNoteIsWritten(t *testing.T) {
	b := seatBench(t)
	otherFolder := "socle/proxy-other"
	for folder, serviceID := range map[string]string{seatFolder: "svc_proxy", otherFolder: "svc_other"} {
		project := agentwire.ComposeProjectOf(folder)
		if _, refused := seatOrder(t, folder, serviceID, seatCompose(t, project, serviceID)); refused != nil {
			t.Fatalf("%s refused at acceptance: %+v", serviceID, refused)
		}
	}
	if _, err := b.tools.holdProxySeat(context.Background(), "svc_proxy", seatFolder); err != nil {
		t.Fatalf("first deploy: %v", err)
	}
	_, err := b.tools.holdProxySeat(context.Background(), "svc_other", seatFolder)
	var refusal *orderError
	if err == nil || !errors.As(err, &refusal) || refusal.reason != agentwire.ReasonBadOrder {
		t.Fatalf("second deploy was not refused bad_order: %v", err)
	}
	if b.compose.networks != 1 {
		t.Fatalf("networks created: %d", b.compose.networks)
	}
	if seat, held, err := b.tools.loadProxySeat(); err != nil || !held || seat.ServiceID != "svc_proxy" {
		t.Fatalf("note: %+v held %v err %v", seat, held, err)
	}
}
