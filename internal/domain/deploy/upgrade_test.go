package deploy_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const binaryUnitID = "unt_00000000000000a3"

// world tient l'annuaire et le journal des appels : l'ordre des écritures et
// de l'envoi se lit dans calls. Il tient le verrou du service comme la base :
// busy le dit déjà pris ; locking le fait prendre par le premier ordre, pour
// une course. sendErr échoue après le verrou pris, comme une livraison.
type world struct {
	mutex   sync.Mutex
	service directory.Service
	offered string
	// L'empreinte que l'agent a lue pour la version offerte.
	offeredDigest string
	// La version offerte par unité, quand elle diffère d'une unité à l'autre.
	offeredByUnit map[string]string
	calls         []string
	busy          bool
	locking       bool
	// sendErr refuse l'envoi avant que le run soit écrit ; undelivered le
	// livre raté : le run est écrit, puis fini sans être arrivé.
	sendErr     error
	undelivered bool
	sentJSON    []json.RawMessage
	// Les versions du service ; upgradeBench pose une active.
	releases []deploy.Release
	// Le geste que chaque annonce d'images a nommé.
	announcedVia []directory.ImageVia
}

func (w *world) ListServiceReleases(context.Context, string) ([]deploy.Release, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return slices.Clone(w.releases), nil
}

func (w *world) GetServiceRelease(context.Context, string, int) (deploy.Release, error) {
	return deploy.Release{}, deploy.ErrReleaseNotFound
}

func (w *world) RenameServiceRelease(context.Context, string, int, string) error {
	return deploy.ErrReleaseNotFound
}

func (w *world) FillReleaseFiles(context.Context, directory.ServiceDefinition) error { return nil }

func (w *world) KeepAwaitingRelease(context.Context, string, time.Time) (int, error) {
	return 0, deploy.ErrNoDecisionAwaits
}

// NoteLateReport fait ce que le store fait : la raison se pose une fois, sur
// une version en échec close par le serveur.
func (w *world) NoteLateReport(_ context.Context, runID, reason string) (bool, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	for index, release := range w.releases {
		if release.RunID == runID && release.State == deploy.ReleaseFailed && (release.Reason == "" || release.Reason == action.ReasonTimeout) {
			w.releases[index].Reason = reason
			return true, nil
		}
	}
	return false, nil
}

// settle clôt la version de ce run comme la transaction du run le fait
// (deploy.ReleaseStateOf) : une réussite passe l'active d'avant en
// superseded.
func (w *world) settle(run action.Run) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.settleLocked(run)
}

// settleLocked est settle, le verrou du banc déjà tenu.
func (w *world) settleLocked(run action.Run) {
	state, settles := deploy.ReleaseStateOf(run)
	if !settles {
		return
	}
	for index, release := range w.releases {
		switch {
		case release.RunID == run.ID && release.State == deploy.ReleasePending:
			w.releases[index].State, w.releases[index].Reason = state, run.Reason
		case state == deploy.ReleaseActive && release.State == deploy.ReleaseActive:
			w.releases[index].State = deploy.ReleaseSuperseded
		}
	}
	// Ce que fait le magasin dans la transaction qui clôt un ordre jamais arrivé.
	if deploy.NeverArrived(run) {
		tried := slices.IndexFunc(w.releases, func(release deploy.Release) bool { return release.RunID == run.ID })
		images, err := deploy.ImagesBefore(w.releases, w.releases[tried])
		if err != nil {
			panic(err)
		}
		for _, image := range images {
			w.writeImage(image)
		}
	}
}

// current rend une copie de l'annuaire : une montée qui écrit ne change pas
// ce qu'une autre a déjà lu.
func (w *world) current() directory.Service {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	service := w.service
	service.Units = slices.Clone(w.service.Units)
	return service
}

func (w *world) GetDeclaredService(context.Context, string) (directory.Service, error) {
	return w.current(), nil
}

func (w *world) ListAddresses(context.Context, string) ([]directory.Address, error) {
	return nil, nil
}

func (w *world) ListDeclaredServices(context.Context, directory.Filter) ([]directory.Service, error) {
	return []directory.Service{w.current()}, nil
}

func (w *world) ListContainers(context.Context, string) ([]container.Container, error) {
	return nil, nil
}

func (w *world) LatestSample(context.Context, string) (resource.Sample, error) {
	return resource.Sample{}, resource.ErrNoSample
}

func (w *world) GetUnit(_ context.Context, id string) (directory.Unit, error) {
	return fakeServices{service: w.current()}.GetUnit(context.Background(), id)
}

func (w *world) OfferedVersion(_ context.Context, unitID string) (string, string, bool, error) {
	offered := w.offered
	if version, found := w.offeredByUnit[unitID]; found {
		offered = version
	}
	return offered, w.offeredDigest, offered != "", nil
}

func (w *world) SetUnitImage(_ context.Context, unitID, version, digest string) error {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.writeImage(container.UnitImage{UnitID: unitID, Version: version, Digest: digest})
	return nil
}

func (w *world) AnnounceImages(_ context.Context, _ string, _ directory.Service, via directory.ImageVia) error {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.announcedVia = append(w.announcedVia, via)
	return nil
}

// writeImage écrit l'image d'une unité et note l'écriture ; l'appelant tient
// le verrou du banc.
func (w *world) writeImage(image container.UnitImage) {
	w.calls = append(w.calls, strings.TrimSpace("set "+image.UnitID+" "+image.Version+" "+image.Digest))
	for index := range w.service.Units {
		if w.service.Units[index].ID == image.UnitID {
			w.service.Units[index].Version, w.service.Units[index].Digest = image.Version, image.Digest
		}
	}
}

func (w *world) SetServiceLife(context.Context, string, directory.Life) error { return nil }

func (w *world) PurgeService(context.Context, string) error { return nil }

func (w *world) AnnounceRestored(context.Context, string, directory.ServiceDefinition) error {
	return nil
}

func (w *world) AnnounceRestoreRefused(context.Context, string, string, string) error { return nil }

func (w *world) JudgeAddressProtection(context.Context, string, string, directory.AddressProtection, string) (directory.Service, directory.Address, error) {
	return directory.Service{}, directory.Address{}, nil
}

func (w *world) ProtectAddress(context.Context, string, string, directory.AddressProtection, string) (directory.Address, error) {
	return directory.Address{}, nil
}

func (w *world) HoldProxySubnet(context.Context, string, string) error { return nil }

func (w *world) MachineProxySubnets(context.Context, string) (string, []string, error) {
	return testServicesRange, nil, nil
}

func (w *world) ManageService(context.Context, string, directory.ManageTrigger) (directory.Service, error) {
	w.calls = append(w.calls, "manage")
	return w.service, nil
}

func (w *world) Adoption(context.Context, string, string) (directory.Adoption, error) {
	return directory.Adoption{}, nil
}

func (w *world) AdoptService(context.Context, string, directory.Destination, string) (directory.Service, error) {
	return directory.Service{}, nil
}

func (w *world) SendAndAwait(context.Context, action.ServiceOrder, time.Duration) (action.Result, error) {
	return action.Result{}, action.ErrAwaitTimeout
}

func (w *world) SendForService(ctx context.Context, order action.ServiceOrder) (action.Run, error) {
	run := action.Run{ID: "run1", Kind: order.Kind, ServiceID: order.ServiceID, MachineID: order.MachineID}
	if err := w.takeLock(); err != nil {
		return action.Run{}, err
	}
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if w.sendErr != nil {
		return action.Run{}, w.sendErr
	}
	// Le run, ses images et sa version s'écrivent ensemble, ou pas du tout.
	if order.Release != nil {
		for _, image := range order.Release.Images {
			w.writeImage(image)
		}
	}
	w.calls = append(w.calls, "send "+string(order.Kind))
	w.sentJSON = append(w.sentJSON, order.Params)
	if order.Release != nil {
		// La version pending que la transaction du run écrit, au rang suivant.
		// L'auteur est l'acteur du contexte, comme action.insertRun le recopie.
		author := audit.ActorFrom(ctx)
		next := deploy.Release{
			ServiceID: order.ServiceID, State: deploy.ReleasePending, Snapshot: order.Release.Snapshot, RunID: run.ID, Number: 1,
			ActorKind: string(author.Kind), ActorName: author.WrittenName(),
		}
		if len(w.releases) > 0 {
			next.Number = w.releases[0].Number + 1
		}
		w.releases = append([]deploy.Release{next}, w.releases...)
	}
	if order.Secret != nil {
		w.calls = append(w.calls, "secret")
	}
	if w.undelivered {
		run.State, run.Reason = action.StateFailed, action.ReasonUndelivered
		w.settleLocked(run)
	}
	return run, nil
}

// takeLock fait ce que l'index fait à l'écriture du run.
func (w *world) takeLock() error {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if w.busy {
		return deploy.ErrServiceBusy
	}
	w.busy = w.locking
	return nil
}

// upgradeBench : le service est déployé, l'agent a tous ses droits, la machine
// est en ligne, et l'agent propose 16.5 pour la base.
func upgradeBench(t *testing.T, change func(*world, *fakeMachines, *fakeRuns)) (*deploy.Service, *world) {
	t.Helper()
	w := &world{service: nextcloud(), offered: "16.5", releases: []deploy.Release{activeReleaseOf(t, nextcloud())}}
	w.service.Life = directory.LifeRunning
	machines := &fakeMachines{status: activeMachine("observe,docker.deploy,docker.update")}
	machines.status.Agent.ServiceRollbackVersion = 1
	runs := &fakeRuns{last: succeededRun()}
	if change != nil {
		change(w, machines, runs)
	}
	return deploy.New(w, w, machines, runs, w, w, slog.New(slog.DiscardHandler)), w
}

// Le geste écrit la version, puis envoie le redéploiement dont le compose
// porte le nouveau tag, sans .env.
func TestUpgrade_WritesTheVersionThenRedeploys(t *testing.T) {
	service, w := upgradeBench(t, nil)

	run, err := service.Upgrade(context.Background(), dbUnitID, "16.5")

	if err != nil || run.Kind != agentwire.KindDockerUpdate {
		t.Fatalf("run %+v, err %v", run, err)
	}
	want := []string{"set " + dbUnitID + " 16.5", "send docker.update"}
	if !slices.Equal(w.calls, want) {
		t.Fatalf("calls %v, want %v: the version is written before the order leaves, and no .env goes", w.calls, want)
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(w.sentJSON[0], &params); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(params.Compose, "image: postgres:16.5\n") || strings.Contains(params.Compose, "postgres:16.4") || params.EnvChange != nil {
		t.Fatalf("compose of the order:\n%s", params.Compose)
	}
}

// La montée part avec son filet ; sa version, en attente, porte la montée
// (deploy.VersionChangeOf) : de quelle version à quelle autre.
func TestUpgrade_SendsTheSafetyNetAndKeepsTheChange(t *testing.T) {
	service, w := upgradeBench(t, nil)
	if _, err := service.Upgrade(context.Background(), dbUnitID, "16.5"); err != nil {
		t.Fatal(err)
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(w.sentJSON[0], &params); err != nil {
		t.Fatal(err)
	}
	if params.Rollback == nil || *params.Rollback != agentwire.DefaultServiceRollback() || !params.Rollback.IsValid() {
		t.Fatalf("safety net %+v", params.Rollback)
	}
	tried := w.releases[0]
	change, isUpgrade, err := deploy.VersionChangeOf(tried, w.releases[1])
	if tried.State != deploy.ReleasePending || tried.RunID != "run1" || err != nil || !isUpgrade ||
		change != (deploy.VersionChange{UnitID: dbUnitID, UnitName: "db", FromVersion: "16.4", ToVersion: "16.5"}) {
		t.Fatalf("release %+v, change %+v %v %v", tried, change, isUpgrade, err)
	}
	// Un redéploiement sans version active à retrouver n'a pas de filet
	// (R-D2-4 : safety_net_test.go le juge avec une version active).
	w.releases = nil
	if _, err := service.Redeploy(context.Background(), serviceID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	var plain agentwire.DockerParams
	if err := json.Unmarshal(w.sentJSON[1], &plain); err != nil || plain.Rollback != nil {
		t.Fatalf("a redeployment carries a safety net: %+v %v", plain.Rollback, err)
	}
}

// Ce que l'agent rapporte d'une montée remet, ou non, la version d'unité
// d'avant dans l'annuaire : un refus avant écriture, ou un retour sur un
// service sans version active (le premier déploiement a raté : rien d'autre
// à remettre). Avec une version active, un retour reprend son instantané
// entier (safety_net_test.go).
func TestSettleUpdate_PutsThePreviousUnitVersionBackOnlyWhenRefusedOrWithoutActive(t *testing.T) {
	firstFailed := activeReleaseOf(t, nextcloud())
	firstFailed.State = deploy.ReleaseFailed
	cases := []struct {
		name     string
		run      action.Run
		releases *deploy.Release
		state    deploy.UpdateState
		restores bool
		failed   bool
	}{
		{"rolled back", action.Run{State: action.StateFailed, Reason: agentwire.ReasonRolledBackVersion}, nil, deploy.UpdateRolledBack, false, false},
		{"return failed too", action.Run{State: action.StateFailed, Reason: agentwire.ReasonRollbackFailed}, nil, deploy.UpdateFailed, false, true},
		{"rolled back after a failed first deploy", action.Run{State: action.StateFailed, Reason: agentwire.ReasonRolledBackVersion}, &firstFailed, deploy.UpdateRolledBack, true, false},
		{"return failed too after a failed first deploy", action.Run{State: action.StateFailed, Reason: agentwire.ReasonRollbackFailed}, &firstFailed, deploy.UpdateFailed, true, true},
		{"refused before writing", action.Run{State: action.StateRefused, Reason: agentwire.ReasonDiskFull}, nil, deploy.UpdateRefused, true, false},
		{"confirmed", action.Run{State: action.StateSucceeded}, nil, deploy.UpdateConfirmed, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) {
				if c.releases != nil {
					w.releases = []deploy.Release{*c.releases}
				}
			})
			if _, err := service.Upgrade(context.Background(), dbUnitID, "16.5"); err != nil {
				t.Fatal(err)
			}
			w.calls = nil
			c.run.ID, c.run.Kind = "run1", agentwire.KindDockerUpdate
			w.settle(c.run)

			end, found, err := service.SettleUpdate(context.Background(), c.run)

			if err != nil || !found {
				t.Fatalf("found %v, err %v", found, err)
			}
			restored := slices.Equal(w.calls, []string{"set " + dbUnitID + " 16.4"})
			if restored != c.restores || (!c.restores && len(w.calls) != 0) {
				t.Fatalf("calls %v, restores want %v", w.calls, c.restores)
			}
			if end.Confirmed != (c.state == deploy.UpdateConfirmed) || end.Failed != c.failed || end.FromVersion != "16.4" ||
				end.ToVersion != "16.5" || end.UnitName != "db" || end.ServiceName != "nextcloud" {
				t.Fatalf("end %+v", end)
			}
		})
	}
}

func TestSettleUpdate_IgnoresWhatIsNotAnUpdateInTheMaking(t *testing.T) {
	service, w := upgradeBench(t, nil)
	if _, err := service.Upgrade(context.Background(), dbUnitID, "16.5"); err != nil {
		t.Fatal(err)
	}
	w.calls = nil
	for name, run := range map[string]action.Run{
		"still accepted": {ID: "run1", Kind: agentwire.KindDockerUpdate, State: action.StateAccepted},
		"timed out":      {ID: "run1", Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: "timeout"},
		"another kind":   {ID: "run1", Kind: agentwire.KindDockerDeploy, State: action.StateFailed, Reason: agentwire.ReasonRolledBackVersion},
		"a redeployment": {ID: "run9", Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: agentwire.ReasonRolledBackVersion},
	} {
		if _, found, err := service.SettleUpdate(context.Background(), run); found || err != nil {
			t.Errorf("%s: settled (%v, %v)", name, found, err)
		}
	}
	if len(w.calls) != 0 || w.releases[0].State != deploy.ReleasePending {
		t.Fatalf("calls %v, release %+v", w.calls, w.releases[0])
	}
}

func TestRollBack_AsksTheAgentForTheProjectOnly(t *testing.T) {
	service, w := upgradeBench(t, nil)
	if _, err := service.RollBack(context.Background(), serviceID); err != nil {
		t.Fatal(err)
	}
	var params map[string]any
	if err := json.Unmarshal(w.sentJSON[0], &params); err != nil || len(params) != 1 || params["project"] != "nextcloud" {
		t.Fatalf("params %v %v", params, err)
	}
	if !slices.Equal(w.calls, []string{"send docker.rollback"}) {
		t.Fatalf("calls %v", w.calls)
	}
}

// Chaque refus se juge avant l'écriture : rien n'est écrit, rien ne part.
func TestUpgrade_EachRefusalWritesNothing(t *testing.T) {
	cases := []struct {
		name    string
		unit    string
		version string
		change  func(*world, *fakeMachines, *fakeRuns)
		want    error
	}{
		{name: "unknown unit", unit: "unt_inconnue", version: "16.5", want: directory.ErrUnitNotFound},
		{
			name: "binary unit", unit: binaryUnitID, version: "16.5", want: directory.ErrUnitNotContainer,
			change: func(w *world, _ *fakeMachines, _ *fakeRuns) {
				w.service.Units = append(w.service.Units, directory.Unit{ID: binaryUnitID, ServiceID: serviceID, Name: "agent", Kind: directory.UnitBinary, SystemdUnit: "agent.service"})
			},
		},
		{
			name: "never deployed", unit: dbUnitID, version: "16.5", want: deploy.ErrNotDeployed,
			change: func(w *world, _ *fakeMachines, _ *fakeRuns) { w.service.Life = directory.LifeDeclared },
		},
		{
			name: "right missing", unit: dbUnitID, version: "16.5", want: deploy.ErrRightMissing,
			change: func(_ *world, machines *fakeMachines, _ *fakeRuns) {
				machines.status = activeMachine("observe,docker.deploy")
			},
		},
		{
			name: "machine offline", unit: dbUnitID, version: "16.5", want: action.ErrMachineOffline,
			change: func(_ *world, machines *fakeMachines, _ *fakeRuns) { machines.status.Online = false },
		},
		{
			name: "no agent", unit: dbUnitID, version: "16.5", want: machine.ErrNoAgent,
			change: func(_ *world, machines *fakeMachines, _ *fakeRuns) {
				machines.status.Agent.RevokedAt = machines.status.Agent.EnrolledAt
			},
		},
		{
			name: "agent cannot go back by itself", unit: dbUnitID, version: "16.5", want: deploy.ErrRollbackUnavailable,
			change: func(_ *world, machines *fakeMachines, _ *fakeRuns) { machines.status.Agent.ServiceRollbackVersion = 0 },
		},
		{
			name: "digest pinned, none offered", unit: appUnitID, version: "29.0.5", want: deploy.ErrUnitPinnedDigest,
			change: func(w *world, _ *fakeMachines, _ *fakeRuns) { w.offered = "29.0.5" },
		},
		{
			name: "another gesture holds the service", unit: dbUnitID, version: "16.5", want: deploy.ErrServiceBusy,
			change: func(w *world, _ *fakeMachines, _ *fakeRuns) { w.busy = true },
		},
		{name: "nothing offered", unit: dbUnitID, version: "16.5", want: deploy.ErrVersionNotOffered, change: func(w *world, _ *fakeMachines, _ *fakeRuns) { w.offered = "" }},
		{name: "another version", unit: dbUnitID, version: "16.6", want: deploy.ErrVersionNotOffered},
		{name: "a space too much", unit: dbUnitID, version: "16.5 ", want: deploy.ErrVersionNotOffered},
		{name: "another case", unit: dbUnitID, version: "V16.5", want: deploy.ErrVersionNotOffered},
		{
			name: "tag the compose refuses", unit: dbUnitID, version: "16.5 --privileged", want: directory.ErrVersionInvalid,
			change: func(w *world, _ *fakeMachines, _ *fakeRuns) { w.offered = "16.5 --privileged" },
		},
	}
	// Un tag hostile que l'annuaire aurait offert (registre piégé, ligne
	// ancienne) : refusé avant le rendu, même égal à l'offre. « : » et « / »
	// passeraient le motif du compose, qui les lit comme le nom de l'image.
	for _, hostile := range []string{
		"16.5$x", "16.5${POSTGRES_PASSWORD}", "16.5#x", "16.5\nprivileged: true", "16.5:x", "evil.example/x:1",
		"16.5@sha256:" + strings.Repeat("0", 64), "latest", "LATEST", ".16", "-16", strings.Repeat("1", 129),
	} {
		want := directory.ErrVersionInvalid
		if strings.EqualFold(hostile, "latest") {
			want = directory.ErrVersionLatest
		}
		cases = append(cases, struct {
			name    string
			unit    string
			version string
			change  func(*world, *fakeMachines, *fakeRuns)
			want    error
		}{
			name: "hostile " + hostile, unit: dbUnitID, version: hostile, want: want,
			change: func(w *world, _ *fakeMachines, _ *fakeRuns) { w.offered = hostile },
		})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service, w := upgradeBench(t, c.change)
			before := nextcloud().Units[1].Version

			run, err := service.Upgrade(context.Background(), c.unit, c.version)

			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if len(w.calls) != 0 || run.ID != "" || w.service.Units[1].Version != before || len(w.releases) != 1 {
				t.Fatalf("a refusal wrote or sent: %v %+v %q %+v", w.calls, run, w.service.Units[1].Version, w.releases)
			}
		})
	}
}

// Les refus qui viennent de l'état portent une clé que l'interface traduit.
func TestUpgrade_RefusalsCarryTheirKey(t *testing.T) {
	for want, err := range map[string]error{
		"deploy.version_not_offered":   deploy.ErrVersionNotOffered,
		"deploy.unit_pinned_digest":    deploy.ErrUnitPinnedDigest,
		"directory.unit_not_container": directory.ErrUnitNotContainer,
	} {
		if key, ok := refusal.KeyOf(err); !ok || key != want {
			t.Errorf("key %q, want %q", key, want)
		}
	}
	if !refusal.IsConflict(deploy.ErrVersionNotOffered) || !refusal.IsConflict(deploy.ErrUnitPinnedDigest) {
		t.Error("a state refusal is a conflict (409)")
	}
}

// L'envoi refusé avant l'écriture du run n'écrit rien : ni version, ni
// déclaration. L'erreur revient à l'opérateur.
func TestUpgrade_ARefusedSendWritesNothing(t *testing.T) {
	service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) { w.sendErr = action.ErrMachineOffline })

	_, err := service.Upgrade(context.Background(), dbUnitID, "16.5")

	if !errors.Is(err, action.ErrMachineOffline) {
		t.Fatalf("got %v", err)
	}
	if w.service.Units[1].Version != "16.4" || len(w.calls) != 0 || len(w.releases) != 1 {
		t.Fatalf("version %q, calls %v, releases %+v", w.service.Units[1].Version, w.calls, w.releases)
	}
}

// R-D1-6 : deux montées simultanées de deux unités d'un service. Le verrou
// tranche : une seule a son run, elle seule écrit sa version ; l'autre reçoit
// deploy.service_busy et l'annuaire garde sa version d'avant.
func TestR_D1_6_TwoSimultaneousUpgradesWriteOneVersion(t *testing.T) {
	for round := range 50 {
		service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) {
			w.locking = true
			w.service.Units[0].Digest = ""
			w.offeredByUnit = map[string]string{appUnitID: "29.0.5", dbUnitID: "16.5"}
		})
		units := []string{appUnitID, dbUnitID}
		versions := map[string]string{appUnitID: "29.0.5", dbUnitID: "16.5"}
		runs, errs := make([]action.Run, 2), make([]error, 2)
		var start, done sync.WaitGroup
		start.Add(1)
		for index, unitID := range units {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				runs[index], errs[index] = service.Upgrade(context.Background(), unitID, versions[unitID])
			}()
		}
		start.Done()
		done.Wait()

		accepted, refused := -1, -1
		for index, err := range errs {
			switch {
			case err == nil:
				accepted = index
			case errors.Is(err, deploy.ErrServiceBusy):
				refused = index
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if accepted < 0 || refused < 0 || runs[refused].ID != "" {
			t.Fatalf("round %d: errors %v: want one run and one busy refusal", round, errs)
		}
		written, kept := units[accepted], units[refused]
		final := w.current()
		for _, unit := range final.Units {
			switch unit.ID {
			case written:
				if unit.Version != versions[written] {
					t.Fatalf("round %d: the accepted upgrade did not write %s: %q", round, written, unit.Version)
				}
			case kept:
				if before := nextcloud().Units; unit.Version != versionOf(before, kept) {
					t.Fatalf("round %d: the refused upgrade wrote %s: %q", round, kept, unit.Version)
				}
			}
		}
		change, isUpgrade, err := deploy.VersionChangeOf(w.releases[0], w.releases[1])
		if len(w.releases) != 2 || err != nil || !isUpgrade || change.UnitID != written {
			t.Fatalf("round %d: releases %+v, change %+v %v", round, w.releases, change, err)
		}
	}
}

func versionOf(units []directory.Unit, unitID string) string {
	for _, unit := range units {
		if unit.ID == unitID {
			return unit.Version
		}
	}
	return ""
}

// Le plan dit la version active, la dernière et la montée qu'elle porte,
// lues dans les versions (R-D2-8) : en attente tant que l'agent n'a rien
// dit, sans fenêtre d'une heure (la coupure du run clôt la version).
func TestPlan_ReadsTheActiveAndLatestReleases(t *testing.T) {
	service, w := upgradeBench(t, nil)
	if _, err := service.Upgrade(context.Background(), dbUnitID, "16.5"); err != nil {
		t.Fatal(err)
	}
	plan, err := service.Plan(context.Background(), serviceID)
	if err != nil || plan.ActiveRelease == nil || plan.ActiveRelease.Number != 1 || plan.LatestRelease == nil ||
		plan.LatestRelease.State != deploy.ReleasePending || plan.LatestChange == nil || plan.LatestChange.ToVersion != "16.5" {
		t.Fatalf("plan %+v %+v %+v %v", plan.ActiveRelease, plan.LatestRelease, plan.LatestChange, err)
	}
	// Coupée par le serveur : la dernière est en échec, la montée reste dite.
	w.settle(action.Run{ID: "run1", Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: action.ReasonTimeout})
	if plan, err = service.Plan(context.Background(), serviceID); err != nil || plan.LatestRelease.State != deploy.ReleaseFailed || plan.LatestChange == nil {
		t.Fatalf("a cut upgrade: %+v %+v %v", plan.LatestRelease, plan.LatestChange, err)
	}
	// Un redéploiement sans montée : la dernière n'en porte pas.
	w.releases = []deploy.Release{w.releases[1]}
	if plan, err = service.Plan(context.Background(), serviceID); err != nil || plan.LatestRelease.Number != 1 || plan.LatestChange != nil {
		t.Fatalf("no upgrade: %+v %+v %v", plan.LatestRelease, plan.LatestChange, err)
	}
}

// Un rapport tardif ferme la montée sans toucher à la version déclarée ; il
// se note une fois sur la version coupée, jamais sur une que l'agent a close.
func TestSettleLateUpdate_ClosesTheChangeWithoutPuttingTheVersionBack(t *testing.T) {
	service, w := upgradeBench(t, nil)
	run, err := service.Upgrade(context.Background(), dbUnitID, "16.5")
	if err != nil {
		t.Fatal(err)
	}
	if _, found, err := service.SettleLateUpdate(context.Background(), run, agentwire.ReasonRolledBackVersion); found || err != nil {
		t.Fatalf("a late report on a release still pending: %v %v", found, err)
	}
	w.settle(action.Run{ID: run.ID, Kind: agentwire.KindDockerUpdate, State: action.StateFailed, Reason: action.ReasonTimeout})
	w.calls = nil
	end, found, err := service.SettleLateUpdate(context.Background(), run, agentwire.ReasonRolledBackVersion)
	if err != nil || !found || !end.Late || !end.Reverted || end.Failed || end.FromVersion != "16.4" || end.ToVersion != "16.5" {
		t.Fatalf("end %+v %v %v", end, found, err)
	}
	if len(w.calls) != 0 || w.releases[0].Reason != agentwire.ReasonRolledBackVersion {
		t.Fatalf("calls %v, release %+v: the directory must not be touched", w.calls, w.releases[0])
	}
	if _, again, _ := service.SettleLateUpdate(context.Background(), run, agentwire.ReasonRolledBackVersion); again {
		t.Fatal("a late report settled twice")
	}
}

// activeReleaseOf : la version active d'un service, son instantané figé.
func activeReleaseOf(t *testing.T, service directory.Service) deploy.Release {
	t.Helper()
	snapshot, err := deploy.SnapshotOf(service.Definition(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return deploy.Release{ServiceID: service.ID, Number: 1, State: deploy.ReleaseActive, Snapshot: snapshot}
}

const newDigest = "sha256:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

// Une unité épinglée par empreinte passe à la nouvelle version avec sa
// nouvelle empreinte, sans qu'on retire l'ancienne à la main : l'image s'écrit
// avec le run, version et empreinte ensemble, et le compose épingle la
// nouvelle.
func TestDeployImages_APinnedUnitMovesWithItsNewDigest(t *testing.T) {
	service, w := upgradeBench(t, nil)

	run, err := service.DeployImages(context.Background(), serviceID, map[string]deploy.Image{
		appUnitID: {Version: "29.0.5", Digest: newDigest}, dbUnitID: {Version: "16.5"},
	}, "", operatorOrigin)

	if err != nil || run.Kind != agentwire.KindDockerUpdate {
		t.Fatalf("run %+v, err %v", run, err)
	}
	final := w.current()
	if final.Units[0].Version != "29.0.5" || final.Units[0].Digest != newDigest || final.Units[1].Version != "16.5" {
		t.Fatalf("units %+v", final.Units)
	}
	want := []string{"set " + appUnitID + " 29.0.5 " + newDigest, "set " + dbUnitID + " 16.5", "send docker.update"}
	if !slices.Equal(w.calls, want) {
		t.Fatalf("calls %v, want %v: both units are written with the run, once", w.calls, want)
	}
	var params agentwire.DockerParams
	if err := json.Unmarshal(w.sentJSON[0], &params); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(params.Compose, "nextcloud:29.0.5@"+newDigest) || strings.Contains(params.Compose, "0123456789abcdef") {
		t.Fatalf("compose of the order:\n%s", params.Compose)
	}
}

// Par la route de montée aussi : l'unité épinglée prend la version offerte
// avec l'empreinte que l'agent a lue pour elle, sans qu'on retire l'épingle.
func TestUpgrade_APinnedUnitTakesTheOfferedDigest(t *testing.T) {
	service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) {
		w.offered, w.offeredDigest = "29.0.5", newDigest
	})

	run, err := service.Upgrade(context.Background(), appUnitID, "29.0.5")

	if err != nil || run.Kind != agentwire.KindDockerUpdate {
		t.Fatalf("run %+v, err %v", run, err)
	}
	if final := w.current(); final.Units[0].Version != "29.0.5" || final.Units[0].Digest != newDigest {
		t.Fatalf("units %+v", final.Units)
	}
	if want := []string{"set " + appUnitID + " 29.0.5 " + newDigest, "send docker.update"}; !slices.Equal(w.calls, want) {
		t.Fatalf("calls %v, want %v", w.calls, want)
	}
}

// operatorOrigin est l'origine des gestes de ces tests : l'acteur d'operator.
var operatorOrigin = audit.ActorFrom(operator())

// L'origine passée à DeployImages est l'auteur de la version, quel que soit
// l'acteur du contexte appelant : un jeton de CI se nommera ainsi (T11-11).
func TestDeployImages_TheOriginIsTheAuthorOfTheRelease(t *testing.T) {
	service, w := upgradeBench(t, nil)
	ci := audit.API("tok_ci", "ci-wiki", "")

	if _, err := service.DeployImages(operator(), serviceID,
		map[string]deploy.Image{dbUnitID: {Version: "16.5"}}, "", ci); err != nil {
		t.Fatal(err)
	}
	if got := w.releases[0]; got.ActorKind != string(audit.ActorAPI) || got.ActorName != ci.WrittenName() {
		t.Fatalf("author %q %q, want the origin %+v", got.ActorKind, got.ActorName, ci)
	}
}

// R-D8-5 : rejouer les mêmes versions et les mêmes empreintes pendant que la
// version est en cours, ou une fois active, rend le même run, sans second
// ordre ; une autre empreinte est un autre appel.
func TestR_D8_5_ReplayingTheSameImagesReturnsTheSameRun(t *testing.T) {
	var runs *fakeRuns
	service, w := upgradeBench(t, func(_ *world, _ *fakeMachines, found *fakeRuns) { runs = found })
	images := map[string]deploy.Image{appUnitID: {Version: "29.0.5", Digest: newDigest}}
	first, err := service.DeployImages(context.Background(), serviceID, images, "", operatorOrigin)
	if err != nil {
		t.Fatal(err)
	}
	runs.last = &first

	for name, settle := range map[string]func(){
		"while the release is pending": func() {},
		"once the release is active": func() {
			first.State = action.StateSucceeded
			w.settle(first)
		},
	} {
		settle()
		again, err := service.DeployImages(context.Background(), serviceID, images, "", operatorOrigin)
		if err != nil || again.ID != first.ID {
			t.Fatalf("%s: run %q, err %v, want %q", name, again.ID, err, first.ID)
		}
		if sent := slices.DeleteFunc(slices.Clone(w.calls), func(call string) bool { return call != "send docker.update" }); len(sent) != 1 || len(w.releases) != 2 {
			t.Fatalf("%s: calls %v, releases %d: a replay sent a second order", name, w.calls, len(w.releases))
		}
	}

	// Une autre empreinte n'est pas le même appel : le service est libre, un
	// second ordre part.
	other := map[string]deploy.Image{appUnitID: {Version: "29.0.5", Digest: "sha256:" + strings.Repeat("1", 64)}}
	if again, err := service.DeployImages(context.Background(), serviceID, other, "", operatorOrigin); err != nil || again.ID == "" || len(w.releases) != 3 {
		t.Fatalf("another digest: %+v %v, releases %d", again, err, len(w.releases))
	}
}

// R-D2-2 : une machine hors ligne ne reçoit rien, et rien n'est écrit : ni
// l'image, ni la version, ni le run. Le refus est un 409 (machine.offline).
func TestR_D2_2_AnOfflineMachineWritesNothing(t *testing.T) {
	service, w := upgradeBench(t, func(_ *world, machines *fakeMachines, _ *fakeRuns) { machines.status.Online = false })

	run, err := service.DeployImages(context.Background(), serviceID, map[string]deploy.Image{dbUnitID: {Version: "16.5"}}, "", operatorOrigin)

	if !errors.Is(err, action.ErrMachineOffline) || !refusal.IsConflict(err) {
		t.Fatalf("got %v", err)
	}
	if key, _ := refusal.KeyOf(err); key != "machine.offline" {
		t.Fatalf("key %q", key)
	}
	if run.ID != "" || len(w.calls) != 0 || len(w.releases) != 1 || w.service.Units[1].Version != "16.4" {
		t.Fatalf("a refusal wrote: %+v %v %+v %q", run, w.calls, w.releases, w.service.Units[1].Version)
	}
}

// Une image mal formée, une unité qui n'est pas au service ou un binaire sont
// refusés avant toute écriture.
func TestDeployImages_RefusesAHostileOrUnknownImageWithoutWriting(t *testing.T) {
	cases := map[string]struct {
		images map[string]deploy.Image
		want   error
	}{
		"no unit":           {map[string]deploy.Image{}, directory.ErrVersionInvalid},
		"unknown unit":      {map[string]deploy.Image{"unt_inconnue": {Version: "1.0"}}, deploy.ErrUnitUnknown},
		"empty version":     {map[string]deploy.Image{dbUnitID: {}}, directory.ErrVersionInvalid},
		"latest":            {map[string]deploy.Image{dbUnitID: {Version: "latest"}}, directory.ErrVersionLatest},
		"a digest as tag":   {map[string]deploy.Image{dbUnitID: {Version: "16.5@" + newDigest}}, directory.ErrVersionInvalid},
		"short digest":      {map[string]deploy.Image{dbUnitID: {Version: "16.5", Digest: "sha256:abc"}}, directory.ErrDigestInvalid},
		"digest injected":   {map[string]deploy.Image{dbUnitID: {Version: "16.5", Digest: newDigest + "\nprivileged: true"}}, directory.ErrDigestInvalid},
		"one good, one bad": {map[string]deploy.Image{dbUnitID: {Version: "16.5"}, appUnitID: {Version: "29.0.5 --x"}}, directory.ErrVersionInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			service, w := upgradeBench(t, nil)

			run, err := service.DeployImages(context.Background(), serviceID, c.images, "", operatorOrigin)

			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if run.ID != "" || len(w.calls) != 0 || len(w.releases) != 1 || w.service.Units[1].Version != "16.4" {
				t.Fatalf("a refusal wrote or sent: %+v %v", run, w.calls)
			}
		})
	}
}

// Un ordre qui n'arrive jamais (livraison ratée) : la version est en échec, et
// les images d'avant, version et empreinte, reviennent dans l'annuaire.
func TestDeployImages_AnUndeliveredOrderPutsThePinsBack(t *testing.T) {
	service, w := upgradeBench(t, func(w *world, _ *fakeMachines, _ *fakeRuns) { w.undelivered = true })
	oldDigest := nextcloud().Units[0].Digest

	run, err := service.DeployImages(context.Background(), serviceID, map[string]deploy.Image{appUnitID: {Version: "29.0.5", Digest: newDigest}}, "", operatorOrigin)

	if err != nil || run.State != action.StateFailed || run.Reason != action.ReasonUndelivered {
		t.Fatalf("run %+v, err %v", run, err)
	}
	if unit := w.current().Units[0]; unit.Version != "29.0.4" || unit.Digest != oldDigest {
		t.Fatalf("unit %q %q: the pins did not come back", unit.Version, unit.Digest)
	}
	if w.releases[0].State != deploy.ReleaseFailed {
		t.Fatalf("release %+v", w.releases[0])
	}
}

// FIX-T1110-AUDIT : le geste qui change les images dit son nom à l'audit :
// DeployImages « service.deploy », Upgrade « upgrade ».
func TestR_AUDIT_ImagesAnnouncementNamesTheCaller(t *testing.T) {
	service, w := upgradeBench(t, nil)
	if _, err := service.DeployImages(context.Background(), serviceID, map[string]deploy.Image{appUnitID: {Version: "29.0.5", Digest: newDigest}}, "", operatorOrigin); err != nil {
		t.Fatal(err)
	}
	if got := w.announcedVia; len(got) != 1 || got[0] != directory.ViaServiceDeploy {
		t.Fatalf("DeployImages announced %v, want [service.deploy]", got)
	}

	service, w = upgradeBench(t, nil)
	if _, err := service.Upgrade(context.Background(), dbUnitID, "16.5"); err != nil {
		t.Fatal(err)
	}
	if got := w.announcedVia; len(got) != 1 || got[0] != directory.ViaUpgrade {
		t.Fatalf("Upgrade announced %v, want [upgrade]", got)
	}
}

// M12 : un ordre refusé avant d'écrire remet toutes les images qu'il avait
// écrites, plusieurs unités à la fois, et une empreinte nouvelle sous le même
// tag, pas seulement la montée d'une seule unité.
func TestSettleUpdate_PutsEveryImageBackWhenRefused(t *testing.T) {
	service, w := upgradeBench(t, nil)
	before := w.current().Units
	run, err := service.DeployImages(context.Background(), serviceID, map[string]deploy.Image{
		appUnitID: {Version: before[0].Version, Digest: newDigest},
		dbUnitID:  {Version: "16.5"},
	}, "", operatorOrigin)
	if err != nil {
		t.Fatal(err)
	}
	run.State, run.Reason = action.StateRefused, agentwire.ReasonDiskFull
	w.settle(run)

	if _, _, err := service.SettleUpdate(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	for index, unit := range w.current().Units {
		if unit.Version != before[index].Version || unit.Digest != before[index].Digest {
			t.Fatalf("unit %s is %q %q, want %q %q", unit.Name, unit.Version, unit.Digest, before[index].Version, before[index].Digest)
		}
	}
}

// R-D3-8 : « Redéployer » refuse une variable obligatoire saisie jamais vue ;
// une montée non (ARB-186, option b). Son rapport pose les noms vus, et un
// refus ici bloquerait une mise à jour de sécurité pour une variable que le
// .env a peut-être.
func TestR_D3_8_AnUpgradeIsNotRefusedOnAVariableNeverSeen(t *testing.T) {
	service, w := upgradeBench(t, nil)
	w.service = withVariables(w.service, declaredVariable{name: "SMTP_PASSWORD", required: true})

	run, err := service.Upgrade(context.Background(), dbUnitID, "16.5")

	if err != nil || run.Kind != agentwire.KindDockerUpdate {
		t.Fatalf("run %+v, err %v: an upgrade is not judged on variables", run, err)
	}
	if len(w.sentJSON) != 1 {
		t.Fatalf("%d orders left, want 1", len(w.sentJSON))
	}
}

// Les images d'un jeton se disent par nom d'unité ; un nom que le service ne
// déclare pas est refusé, et aucun ne passe pour un identifiant.
func TestImagesOfUnitNames_TranslatesNamesAndRefusesAnUnknownOne(t *testing.T) {
	_, w := upgradeBench(t, nil)

	got, err := deploy.ImagesOfUnitNames(w.service, map[string]deploy.Image{"db": {Version: "16.5"}})
	if err != nil || len(got) != 1 || got[dbUnitID].Version != "16.5" {
		t.Fatalf("by name: %v, %v", got, err)
	}
	for _, name := range []string{"cache", dbUnitID} {
		if _, err := deploy.ImagesOfUnitNames(w.service, map[string]deploy.Image{name: {Version: "1.0"}}); !errors.Is(err, deploy.ErrUnitUnknown) {
			t.Errorf("%q: got %v, want ErrUnitUnknown", name, err)
		}
	}
}
