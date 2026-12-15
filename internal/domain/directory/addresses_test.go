package directory_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// recordingJudge note chaque adresse jugée, et sa machine.
type recordingJudge struct {
	mu       sync.Mutex
	hosts    []string
	machines [][]string
	ssoHosts [][]string
}

func (j *recordingJudge) Judge(_ context.Context, address directory.Address, machine directory.MachineReach) directory.Verdict {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.hosts = append(j.hosts, address.Host)
	j.machines = append(j.machines, machine.Addresses)
	j.ssoHosts = append(j.ssoHosts, machine.SSOHosts)
	return directory.Verdict{CheckedAt: testNow, Name: directory.VerdictLine{Tone: directory.ToneOK}}
}

func (j *recordingJudge) JudgeName(_ context.Context, host string, machine directory.MachineReach) directory.VerdictLine {
	return j.Judge(context.Background(), directory.Address{Host: host}, machine).Name
}

func (j *recordingJudge) CheckBaseDomain(context.Context, directory.MachineReach) directory.BaseDomainVerdict {
	return directory.BaseDomainVerdict{CheckedAt: testNow, VerdictLine: directory.VerdictLine{Tone: directory.ToneOK}}
}

func (j *recordingJudge) count() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.hosts)
}

func benchWithAddress(t *testing.T) (*bench, *recordingJudge, directory.Service, string) {
	t.Helper()
	b := newBench(t)
	service := mustCreate(t, b, composeDefinition(remoteID))
	addressID := storetest.InsertAddress(t, b.db, service.ID, "cloud.example.org")
	judge := &recordingJudge{}
	b.directory.SetAddressJudge(judge)
	return b, judge, service, addressID
}

// « Vérifier » : le verdict est refait, gardé (le dernier relevé écrase le
// précédent) et rendu ; le service inconnu est refusé.
func TestCheckAddresses_JudgesKeepsAndReturnsTheVerdict(t *testing.T) {
	b, judge, service, addressID := benchWithAddress(t)
	ctx := context.Background()

	addresses, err := b.directory.CheckAddresses(ctx, service.ID)
	if err != nil || len(addresses) != 1 || addresses[0].ID != addressID || addresses[0].Verdict == nil {
		t.Fatalf("adresses %+v, %v", addresses, err)
	}
	if _, err := b.directory.CheckAddresses(ctx, service.ID); err != nil {
		t.Fatal(err)
	}
	read, err := b.db.ListAddresses(ctx, service.ID)
	if err != nil || len(read) != 1 || read[0].Verdict == nil || read[0].Verdict.Name.Tone != directory.ToneOK {
		t.Fatalf("relevé gardé %+v, %v", read, err)
	}
	if judge.count() != 2 {
		t.Errorf("%d verdicts, deux attendus (le second écrase le premier)", judge.count())
	}
	if _, err := b.directory.CheckAddresses(ctx, "svc_inconnu"); err == nil {
		t.Error("un service inconnu est refusé")
	}
}

// Le verdict se refait après chaque déploiement réussi : ServiceDeployed ne
// bloque pas l'appelant et ne juge que les adresses de ce service.
func TestAddressVerdict_IsRedoneAfterEachDeploy(t *testing.T) {
	b, judge, service, _ := benchWithAddress(t)
	b.directory.RunBackgroundInline()
	other := mustCreate(t, b, containerDefinition(remoteID, "whoami", "whoami"))
	storetest.InsertAddress(t, b.db, other.ID, "who.example.org")

	b.directory.ServiceDeployed(service.ID)

	if judge.count() != 1 || judge.hosts[0] != "cloud.example.org" {
		t.Errorf("adresses jugées %v, seule celle du service déployé attendue", judge.hosts)
	}
	b.directory.ServiceDeployed("svc_inconnu")
	if judge.count() != 1 {
		t.Errorf("un service inconnu a été jugé : %v", judge.hosts)
	}
}

// Toutes les 30 minutes : un tour au démarrage, puis un par attente de
// AddressCheckPeriod, jusqu'à l'annulation du contexte.
func TestAddressVerdict_IsRedoneEveryThirtyMinutes(t *testing.T) {
	b, judge, _, _ := benchWithAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var delays []time.Duration
	b.directory.SetPause(func(_ context.Context, delay time.Duration) bool {
		delays = append(delays, delay)
		if len(delays) == 3 {
			cancel()
			return false
		}
		return true
	})

	b.directory.WatchAddresses(ctx)

	if judge.count() != 3 {
		t.Errorf("%d tours, trois attendus", judge.count())
	}
	for _, delay := range delays {
		if delay != 30*time.Minute {
			t.Errorf("attente %v, 30 minutes attendues", delay)
		}
	}
}

// L'adresse que serve voit de la machine passe au verdict : c'est de là que
// la ligne Nom compare.
func TestCheckAddresses_GivesTheJudgeTheAddressOfTheMachine(t *testing.T) {
	b, judge, service, _ := benchWithAddress(t)
	machineAddress := "203.0.113.7:51820"
	enrolled, err := b.machines.Get(context.Background(), remoteID)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.db.RecordConnection(context.Background(), machine.Connection{MachineID: remoteID, AgentID: enrolled.Agent.ID, Address: machineAddress, At: testNow}); err != nil {
		t.Fatal(err)
	}

	if _, err := b.directory.CheckAddresses(context.Background(), service.ID); err != nil {
		t.Fatal(err)
	}

	if len(judge.machines) != 1 || len(judge.machines[0]) != 1 || judge.machines[0][0] != machineAddress {
		t.Errorf("adresses de la machine %v", judge.machines)
	}
}

// R-D5-21 : le verdict reçoit les hôtes des adresses du service qui fournit
// sso sur la machine, et d'eux seuls.
func TestR_D5_21_TheJudgeIsGivenTheAddressesOfTheSSOService(t *testing.T) {
	b, judge, service, _ := benchWithAddress(t)
	ctx := context.Background()
	definition := composeDefinition(remoteID)
	definition.Name, definition.ComposeProject, definition.Nature = "auth", "auth", directory.NatureInfra
	definition.Provides = []directory.Capability{directory.CapabilitySSO}
	definition.Units = []directory.UnitDefinition{{Name: "app", Image: "authelia/authelia", Version: "4.38.17"}}
	auth := mustCreate(t, b, definition)
	storetest.InsertAddress(t, b.db, auth.ID, "auth.example.org")

	if _, err := b.directory.CheckAddresses(ctx, service.ID); err != nil {
		t.Fatal(err)
	}

	if len(judge.ssoHosts) != 1 || len(judge.ssoHosts[0]) != 1 || judge.ssoHosts[0][0] != "auth.example.org" {
		t.Errorf("hôtes du SSO %v, seul auth.example.org attendu (pas cloud.example.org)", judge.ssoHosts)
	}
}

// Le verdict d'après un déploiement porte le contexte de serve : à l'arrêt, un
// contexte annulé n'écrit aucun verdict (échec fermé).
func TestAddressVerdict_AfterADeployStopsWhenServeStops(t *testing.T) {
	b, judge, service, _ := benchWithAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.directory.RunBackgroundWith(ctx)

	b.directory.ServiceDeployed(service.ID)

	if judge.count() != 0 {
		t.Errorf("%d verdict(s) écrit(s) après l'arrêt de serve", judge.count())
	}
	read, err := b.db.ListAddresses(context.Background(), service.ID)
	if err != nil || len(read) != 1 || read[0].Verdict != nil {
		t.Errorf("relevé gardé après l'arrêt : %+v %v", read, err)
	}
}

// Sans lanceur (un binaire qui ne fait pas tourner les boucles), un déploiement
// réussi ne juge rien.
func TestAddressVerdict_WithoutASpawnerNothingFollowsADeploy(t *testing.T) {
	b, judge, service, _ := benchWithAddress(t)

	b.directory.ServiceDeployed(service.ID)

	if judge.count() != 0 {
		t.Errorf("%d verdict(s) sans lanceur", judge.count())
	}
}

// setup lit la ligne « Nom » de l'interface seule, avant que le proxy ne
// demande un certificat (Let's Encrypt limite les échecs par nom), puis les
// trois. Rien n'est gardé : l'interface n'est pas une adresse en base.
func TestJudgeInterface_ReadsTheNameAloneThenTheThreeLines(t *testing.T) {
	b, judge, _, _ := benchWithAddress(t)
	ctx := context.Background()
	if _, err := b.directory.JudgeInterface(ctx, remoteID, true); !errors.Is(err, directory.ErrInterfaceHostMissing) {
		t.Fatalf("without public_url: %v", err)
	}
	b.directory.SetInterfaceURL("https://admin.example.org")
	named, err := b.directory.JudgeInterface(ctx, remoteID, true)
	if err != nil || named.Name.Tone != directory.ToneOK || named.Certificate.Tone != directory.ToneIdle || named.Answer.Tone != directory.ToneIdle {
		t.Fatalf("name only %+v, %v", named, err)
	}
	if _, err := b.directory.JudgeInterface(ctx, remoteID, false); err != nil {
		t.Fatal(err)
	}
	if judge.count() != 2 || judge.hosts[1] != "admin.example.org" {
		t.Fatalf("judged %v", judge.hosts)
	}
}
