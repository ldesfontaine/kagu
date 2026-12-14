package alert_test

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
)

// maintenanceRig : l'entretien d'une machine distante, sur le moteur d'alertes
// et l'horloge du banc.
type maintenanceRig struct {
	*fixture
	service *osupdate.Service
}

func newMaintenanceRig(t *testing.T) maintenanceRig {
	t.Helper()
	f := newFixture(t)
	f.enrollRemote(t)
	service := osupdate.New(f.db)
	service.SetClock(func() time.Time { return f.clock })
	service.SetAlerter(f.Engine)
	return maintenanceRig{fixture: f, service: service}
}

// record envoie un relevé d'apt sur des listes fraîches, avec ce nombre de
// mises à jour de sécurité et un noyau plus récent installé si reboot.
func (r maintenanceRig) record(t *testing.T, security int, reboot bool) {
	t.Helper()
	report := osupdate.Report{
		PackageManager: osupdate.PackageManagerApt, Pending: security, Security: security,
		KernelRunning: "6.1.0-25", KernelInstalled: "6.1.0-25",
		ListsRefreshedAt: r.clock.Add(-time.Hour).Unix(),
		Packages:         []osupdate.Package{},
	}
	if reboot {
		report.KernelInstalled = "6.1.0-26"
	}
	r.send(t, report)
}

func (r maintenanceRig) send(t *testing.T, report osupdate.Report) {
	t.Helper()
	if err := r.service.Record(context.Background(), remoteID, report); err != nil {
		t.Fatal(err)
	}
}

// R-E1-9 : une sécurité en attente depuis 7 jours ouvre os_security_pending
// (attention, une par machine) ; 6 jours 23 h, non ; le relevé suivant à zéro la
// ferme.
func TestR_E1_9_ASecurityUpdateWaitingSevenDaysOpensTheAlertAndAZeroReadingClosesIt(t *testing.T) {
	rig := newMaintenanceRig(t)
	rig.record(t, 3, false)
	rig.advance(7*24*time.Hour - time.Hour)
	rig.record(t, 3, false)
	if got := rig.kinds(t); got != "" {
		t.Fatalf("6 jours 23 h : %q", got)
	}
	rig.advance(time.Hour)
	rig.record(t, 2, false)
	if got := rig.kinds(t); got != "os_security_pending:attention" {
		t.Fatalf("7 jours : %q", got)
	}
	opened := rig.only(t, alert.StatusOpen)
	if opened.MachineID != remoteID || opened.Details.Count != 2 {
		t.Errorf("alerte : %+v", opened)
	}
	rig.advance(time.Hour)
	rig.record(t, 0, false)
	if got := rig.kinds(t); got != "" {
		t.Fatalf("relevé à zéro : %q", got)
	}
	if got := rig.open(t, alert.StatusResolved); len(got) != 1 {
		t.Errorf("résolues : %+v", got)
	}
}

// R-E1-9 : de même pour le redémarrage ; le noyau qui tourne est le bon, elle se ferme.
func TestR_E1_9_ARebootWaitingSevenDaysOpensTheAlertAndTheRightKernelClosesIt(t *testing.T) {
	rig := newMaintenanceRig(t)
	rig.record(t, 0, true)
	rig.advance(7*24*time.Hour - time.Hour)
	rig.record(t, 0, true)
	if got := rig.kinds(t); got != "" {
		t.Fatalf("6 jours 23 h : %q", got)
	}
	rig.advance(time.Hour)
	rig.record(t, 0, true)
	if got := rig.kinds(t); got != "os_reboot_pending:attention" {
		t.Fatalf("7 jours : %q", got)
	}
	rig.advance(time.Hour)
	rig.record(t, 0, false)
	if got := rig.kinds(t); got != "" {
		t.Fatalf("noyau à jour : %q", got)
	}
}

// R-E1-9, R-E1-6 : une machine qui cesse d'envoyer le relevé garde son alerte ;
// un relevé sans apt, en échec ou aux listes périmées ne la ferme pas, et n'en
// ouvre aucune.
func TestR_E1_9_AMissingOrUnreadableReadingNeverClosesNorOpens(t *testing.T) {
	rig := newMaintenanceRig(t)
	rig.record(t, 1, true)
	rig.advance(osupdate.AlertAfter)
	rig.record(t, 1, true)
	const both = "os_security_pending:attention,os_reboot_pending:attention"
	if got := rig.kinds(t); got != both && got != "os_reboot_pending:attention,os_security_pending:attention" {
		t.Fatalf("ouvertes : %q", got)
	}
	opened := rig.kinds(t)

	// Un mois sans relevé : rien ne se ferme.
	rig.advance(30 * 24 * time.Hour)
	if got := rig.kinds(t); got != opened {
		t.Fatalf("machine muette : %q", got)
	}
	// apt en échec, sans apt, listes de plus de 7 jours à zéro : rien ne se ferme.
	rig.send(t, osupdate.Report{PackageManager: osupdate.PackageManagerApt, Failed: true, Reason: osupdate.ReasonAptFailed, Packages: []osupdate.Package{}})
	rig.send(t, osupdate.Report{Packages: []osupdate.Package{}})
	rig.send(t, osupdate.Report{
		PackageManager: osupdate.PackageManagerApt, KernelRunning: "6.1.0-26", KernelInstalled: "6.1.0-26",
		ListsRefreshedAt: rig.clock.Add(-osupdate.ListsStaleAfter - time.Hour).Unix(), Packages: []osupdate.Package{},
	})
	if got := rig.kinds(t); got != opened {
		t.Fatalf("relevés qui ne disent rien : %q", got)
	}
}

// Une sécurité qui attend depuis moins de 7 jours n'ouvre rien sur une machine
// qui n'a jamais rien eu : le premier relevé ne réveille personne.
func TestOSUpdates_ARecentWaitOpensNothing(t *testing.T) {
	rig := newMaintenanceRig(t)
	rig.record(t, 5, true)
	if got := rig.kinds(t); got != "" {
		t.Fatalf("premier relevé : %q", got)
	}
}
