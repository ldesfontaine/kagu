package firststeps_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/auth"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/view/firststeps"
)

// install est une installation d'exemple : chaque champ dit si un fait est là.
type install struct {
	localAgent  bool
	revoked     bool
	localRow    bool
	baseDomain  bool
	targetKinds []string
	deployed    bool
	mode        auth.Mode
	totp        bool
}

func (i install) Get(_ context.Context, id string) (machine.Status, error) {
	if id != machine.LocalID || !i.localRow {
		return machine.Status{}, machine.ErrNotFound
	}
	found := machine.Machine{ID: machine.LocalID, Name: "kagu"}
	if i.localAgent {
		found.Agent = machine.Agent{ID: "agent-1"}
	}
	if i.revoked {
		found.Agent.RevokedAt = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	}
	return machine.Status{Machine: found}, nil
}

func (i install) List(context.Context) ([]machine.Status, error) {
	machines := []machine.Status{{Machine: machine.Machine{ID: "vps-1", Name: "vps-1"}}}
	if i.baseDomain {
		machines = append(machines, machine.Status{Machine: machine.Machine{ID: "vps-2", Name: "vps-2", BaseDomain: "apps.example.org"}})
	}
	return machines, nil
}

func (i install) Overview(context.Context) (restic.Overview, error) {
	var overview restic.Overview
	for _, kind := range i.targetKinds {
		overview.Targets = append(overview.Targets, restic.TargetView{Key: kind + ":1", Kind: kind})
	}
	return overview, nil
}

func (i install) DeployedServiceIDs(context.Context) (map[string]bool, error) {
	if i.deployed {
		return map[string]bool{"svc-ghost": true}, nil
	}
	return map[string]bool{}, nil
}

func (i install) State(context.Context) (auth.State, error) {
	return auth.State{Mode: i.mode, Username: "lucas"}, nil
}

func (i install) TOTPActive(context.Context) (bool, error) {
	return i.totp, nil
}

func list(t *testing.T, i install) map[firststeps.Step]firststeps.Line {
	t.Helper()
	lines, err := firststeps.List(context.Background(), firststeps.Sources{Machines: i, Targets: i, Deployments: i, Access: i})
	if err != nil {
		t.Fatal(err)
	}
	byStep := map[firststeps.Step]firststeps.Line{}
	for _, line := range lines {
		byStep[line.Step] = line
	}
	return byStep
}

// fresh : une installation neuve, rien de fait, en connexion native.
func fresh() install {
	return install{mode: auth.ModeNative}
}

func TestList_FreshInstallHasFiveLinesInOrder(t *testing.T) {
	lines, err := firststeps.List(context.Background(), firststeps.Sources{Machines: fresh(), Targets: fresh(), Deployments: fresh(), Access: fresh()})
	if err != nil {
		t.Fatal(err)
	}
	want := firststeps.Steps()
	if len(lines) != len(want) {
		t.Fatalf("lines %+v, want %v", lines, want)
	}
	for index, line := range lines {
		if line.Step != want[index] || line.Done || line.Screen == "" {
			t.Errorf("line %d: %+v", index, line)
		}
	}
}

func TestList_Followed(t *testing.T) {
	cases := []struct {
		name string
		in   install
		done bool
	}{
		{"pas de ligne de la machine Kagu", install{mode: auth.ModeNative}, false},
		{"la ligne sans agent", install{mode: auth.ModeNative, localRow: true}, false},
		{"un agent révoqué", install{mode: auth.ModeNative, localRow: true, localAgent: true, revoked: true}, false},
		{"un agent actif", install{mode: auth.ModeNative, localRow: true, localAgent: true}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := list(t, c.in)[firststeps.StepFollowed]; got.Done != c.done || got.Screen != "/machines" {
				t.Fatalf("followed %+v, want done %v", got, c.done)
			}
		})
	}
}

// R-D5-6 : la ligne est faite dès qu'une machine a un domaine de base (ARB-49,
// point 9).
func TestR_D5_6_TheBaseDomainLineIsDoneWhenAMachineHasOne(t *testing.T) {
	for _, named := range []bool{false, true} {
		in := install{mode: auth.ModeNative, baseDomain: named}
		if got := list(t, in)[firststeps.StepBaseDomain]; got.Done != named || got.Screen != "/machines/local" {
			t.Fatalf("base_domain %+v, want done %v", got, named)
		}
	}
}

func TestList_Backup(t *testing.T) {
	cases := []struct {
		name  string
		kinds []string
		done  bool
	}{
		{"rien", nil, false},
		{"un stockage de Proxmox seul", []string{restic.TargetKindStorage}, false},
		{"une cible restic", []string{restic.TargetKindRestic}, true},
		{"une destination de Kagu", []string{restic.TargetKindDestination}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := install{mode: auth.ModeNative, targetKinds: c.kinds}
			if got := list(t, in)[firststeps.StepBackup]; got.Done != c.done || got.Screen != "/sauvegardes/destinations/nouvelle" {
				t.Fatalf("backup %+v, want done %v", got, c.done)
			}
		})
	}
}

// D6 §5 : « Premiers pas » mène au catalogue, non à la déclaration à la main.
func TestR_D6_5_TheDeployLineLeadsToTheCatalogue(t *testing.T) {
	for _, deployed := range []bool{false, true} {
		in := install{mode: auth.ModeNative, deployed: deployed}
		if got := list(t, in)[firststeps.StepDeploy]; got.Screen != "/catalogue" {
			t.Fatalf("deploy screen %q, want /catalogue", got.Screen)
		}
	}
}

func TestList_Deploy(t *testing.T) {
	for _, deployed := range []bool{false, true} {
		in := install{mode: auth.ModeNative, deployed: deployed}
		if got := list(t, in)[firststeps.StepDeploy]; got.Done != deployed {
			t.Fatalf("deploy %+v, want done %v", got, deployed)
		}
	}
}

func TestList_TOTP(t *testing.T) {
	for _, active := range []bool{false, true} {
		in := install{mode: auth.ModeNative, totp: active}
		if got := list(t, in)[firststeps.StepTOTP]; got.Done != active || got.Screen != "/parametres#acces" {
			t.Fatalf("totp %+v, want done %v", got, active)
		}
	}
}

// En SSO, le code se règle chez le SSO : cinq lignes deviennent quatre.
func TestList_SSOHasNoCodeLine(t *testing.T) {
	lines := list(t, install{mode: auth.ModeForward, totp: true})
	if _, found := lines[firststeps.StepTOTP]; found || len(lines) != 4 {
		t.Fatalf("lines %+v, want four without totp", lines)
	}
}

// Tout fait : la liste est vide, la carte disparaît.
func TestList_AllDoneIsEmpty(t *testing.T) {
	done := install{mode: auth.ModeNative, localRow: true, localAgent: true, baseDomain: true, targetKinds: []string{restic.TargetKindRestic}, deployed: true, totp: true}
	if lines := list(t, done); len(lines) != 0 {
		t.Fatalf("lines %+v, want none", lines)
	}
	sso := install{mode: auth.ModeForward, localRow: true, localAgent: true, baseDomain: true, targetKinds: []string{restic.TargetKindDestination}, deployed: true}
	if lines := list(t, sso); len(lines) != 0 {
		t.Fatalf("sso lines %+v, want none", lines)
	}
}

// Une ligne faite reste tant qu'une autre ne l'est pas.
func TestList_OneLeftKeepsTheDoneLines(t *testing.T) {
	almost := install{mode: auth.ModeNative, localRow: true, localAgent: true, baseDomain: true, targetKinds: []string{restic.TargetKindRestic}, deployed: true}
	lines := list(t, almost)
	if len(lines) != 5 || !lines[firststeps.StepFollowed].Done || lines[firststeps.StepTOTP].Done {
		t.Fatalf("lines %+v", lines)
	}
}

type broken struct{ install }

var errRead = errors.New("read failed")

func (broken) Get(context.Context, string) (machine.Status, error) { return machine.Status{}, errRead }

func TestList_AReadErrorIsReturned(t *testing.T) {
	source := broken{fresh()}
	_, err := firststeps.List(context.Background(), firststeps.Sources{Machines: source, Targets: source, Deployments: source, Access: source})
	if !errors.Is(err, errRead) {
		t.Fatalf("err %v", err)
	}
}
