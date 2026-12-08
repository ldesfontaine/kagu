package deploy_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-D2-8, un seul historique écrit. La montée d'une image, son
// retour et son rapport tardif passent par la version (service_releases)
// seule ; service_updates n'a plus de ligne neuve et reste lisible une
// version. L'alerte et l'audit d'un retour gardent leurs champs,
// lus de la version.

// Le test qui ferme le ticket : une montée revenue. La version est failed,
// service_updates n'a aucune ligne neuve, la ligne ancienne se relit, et
// l'alerte comme l'audit portent les versions d'avant et d'après.
func TestR_D2_8_OnlyReleasesAreWrittenServiceUpdatesStaysReadable(t *testing.T) {
	b := newHistBench(t)
	old := oldUpdate(b.now)
	b.seedOldUpdate(t, old)
	b.deployed(t)

	run := b.upgrading(t, "app", "29.0.5")
	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion, "app | connection refused")
	// Rejoué, le rapport ne lève rien de plus : il n'est pas tardif.
	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion, "app | connection refused")

	rows := b.updateRows(t)
	if len(rows) != 1 || rows[0] != old {
		t.Fatalf("service_updates was written: %+v", rows)
	}
	latest, found, err := b.db.LatestServiceUpdate(context.Background(), b.service.ID)
	if err != nil || !found || latest.RunID != old.RunID || latest.FromVersion != old.FromVersion ||
		latest.ToVersion != old.ToVersion || string(latest.State) != old.State {
		t.Fatalf("the old line no longer reads: %+v %v %v", latest, found, err)
	}

	if len(b.alerts.rolledBack) != 1 {
		t.Fatalf("alerts %+v", b.alerts.rolledBack)
	}
	alert := b.alerts.rolledBack[0]
	if alert.serviceID != b.service.ID || alert.serviceName != "nextcloud" || alert.unitFrom != "29.0.4" ||
		alert.unitTo != "29.0.5" || alert.failed || alert.late || !slices.Equal(alert.journal, []string{"app | connection refused"}) {
		t.Fatalf("alert %+v", alert)
	}
	events := b.rolledBackEvents(t)
	if len(events) != 1 || events[0].ObjectID != run.ID || events[0].Details["version"] != "29.0.4" ||
		events[0].Details["target"] != "29.0.5" || events[0].Details["service_id"] != b.service.ID {
		t.Fatalf("audit %+v", events)
	}
	if got := b.unitOf(t, "app").Version; got != "29.0.4" {
		t.Fatalf("the declaration should be back to 29.0.4, it says %q", got)
	}

	releases := b.releases(t)
	if len(releases) != 2 || releases[0].State != deploy.ReleaseFailed || releases[0].Reason != agentwire.ReasonRolledBackVersion ||
		releases[0].RunID != run.ID || releases[1].State != deploy.ReleaseActive {
		t.Fatalf("releases %+v", releases)
	}
}

// Une montée qui tient : sa version devient active, l'alerte d'un retour se
// referme, et service_updates n'a rien de neuf.
func TestR_D2_8_AConfirmedUpgradeWritesOnlyItsRelease(t *testing.T) {
	b := newHistBench(t)
	b.deployed(t)

	run := b.upgrading(t, "app", "29.0.5")
	b.report(t, run.ID, agentwire.ActionSucceeded, "")

	if rows := b.updateRows(t); len(rows) != 0 {
		t.Fatalf("service_updates was written: %+v", rows)
	}
	if !slices.Equal(b.alerts.updated, []string{b.service.ID}) || len(b.alerts.rolledBack) != 0 {
		t.Fatalf("updated %v, rolled back %+v", b.alerts.updated, b.alerts.rolledBack)
	}
	if got := b.unitOf(t, "app").Version; got != "29.0.5" {
		t.Fatalf("the declaration should keep 29.0.5, it says %q", got)
	}

	releases := b.releases(t)
	if len(releases) != 2 || releases[0].State != deploy.ReleaseActive || releases[0].RunID != run.ID || releases[1].State != deploy.ReleaseSuperseded {
		t.Fatalf("releases %+v", releases)
	}
}

// Un retour raté : l'alerte est en danger, lue de la version ; rien dans
// service_updates.
func TestR_D2_8_AFailedRollbackIsReadFromTheRelease(t *testing.T) {
	b := newHistBench(t)
	b.deployed(t)

	run := b.upgrading(t, "app", "29.0.5")
	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonRollbackFailed, "app | exiting")

	if rows := b.updateRows(t); len(rows) != 0 {
		t.Fatalf("service_updates was written: %+v", rows)
	}
	if len(b.alerts.rolledBack) != 1 || !b.alerts.rolledBack[0].failed || b.alerts.rolledBack[0].unitFrom != "29.0.4" ||
		b.alerts.rolledBack[0].unitTo != "29.0.5" {
		t.Fatalf("alerts %+v", b.alerts.rolledBack)
	}
	if events := b.rolledBackEvents(t); len(events) != 1 || events[0].Details["reason"] != agentwire.ReasonRollbackFailed {
		t.Fatalf("audit %+v", events)
	}

	releases := b.releases(t)
	if len(releases) != 2 || releases[0].State != deploy.ReleaseFailed || releases[0].Reason != agentwire.ReasonRollbackFailed {
		t.Fatalf("releases %+v", releases)
	}
}

// Un refus de l'agent avant d'écrire : rien n'a bougé sur la machine, la
// déclaration reprend la version d'avant, aucune alerte, aucun audit de
// retour ; rien dans service_updates.
func TestR_D2_8_ARefusedUpgradePutsTheVersionBackWithoutAnAlert(t *testing.T) {
	b := newHistBench(t)
	b.deployed(t)

	run := b.upgrading(t, "app", "29.0.5")
	b.report(t, run.ID, agentwire.ActionRefused, agentwire.ReasonDockerDenied)

	if rows := b.updateRows(t); len(rows) != 0 {
		t.Fatalf("service_updates was written: %+v", rows)
	}
	if len(b.alerts.rolledBack) != 0 || len(b.alerts.updated) != 0 || len(b.rolledBackEvents(t)) != 0 {
		t.Fatalf("a refusal raised something: %+v %v", b.alerts.rolledBack, b.alerts.updated)
	}
	if got := b.unitOf(t, "app").Version; got != "29.0.4" {
		t.Fatalf("the declaration should be back to 29.0.4, it says %q", got)
	}

	releases := b.releases(t)
	if len(releases) != 2 || releases[0].State != deploy.ReleaseRefused || releases[1].State != deploy.ReleaseActive {
		t.Fatalf("releases %+v", releases)
	}
}

// Le rapport tardif d'une montée que le serveur a coupée : l'alerte part une
// fois, dite tardive, avec ses versions lues de la version ; la déclaration
// n'est pas remise (D2 §6) ; rejoué, rien ne repart. Rien dans
// service_updates, et la ligne ancienne n'est pas touchée.
func TestR_D2_8_ALateReportIsReadFromTheReleaseOnce(t *testing.T) {
	b := newHistBench(t)
	old := oldUpdate(b.now)
	b.seedOldUpdate(t, old)
	b.deployed(t)

	run := b.upgrading(t, "app", "29.0.5")
	b.report(t, run.ID, agentwire.ActionAccepted, "")
	b.timeOut(t)
	cut, err := b.db.GetActionRun(context.Background(), run.ID)
	if err != nil || cut.State != action.StateFailed {
		t.Fatalf("the run should be cut: %+v %v", cut, err)
	}

	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion, "app | boom")
	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion, "app | boom")

	if rows := b.updateRows(t); len(rows) != 1 || rows[0] != old {
		t.Fatalf("service_updates was written: %+v", rows)
	}
	if len(b.alerts.rolledBack) != 1 {
		t.Fatalf("a late report should raise one alert, not %d: %+v", len(b.alerts.rolledBack), b.alerts.rolledBack)
	}
	alert := b.alerts.rolledBack[0]
	if !alert.late || alert.failed || alert.unitFrom != "29.0.4" || alert.unitTo != "29.0.5" {
		t.Fatalf("alert %+v", alert)
	}
	if events := b.rolledBackEvents(t); len(events) != 1 || events[0].Details["late"] != "true" {
		t.Fatalf("audit %+v", events)
	}
	if got := b.unitOf(t, "app").Version; got != "29.0.5" {
		t.Fatalf("a late report does not rewrite the declaration, it says %q", got)
	}

	releases := b.releases(t)
	if len(releases) != 2 || releases[0].State != deploy.ReleaseFailed || releases[0].RunID != run.ID {
		t.Fatalf("releases %+v", releases)
	}
}

// Critère de D2 §8 : un service sans run depuis 100 jours affiche toujours
// sa version active, lue dans les versions, jamais dans les runs.
func TestR_D2_8_AServiceWithoutRunFor100DaysShowsItsActiveRelease(t *testing.T) {
	b := newHistBench(t)
	b.deployed(t)
	b.now = b.now.Add(100 * 24 * time.Hour)
	if err := b.db.PurgeRuns(context.Background(), b.now.Add(-action.Retention)); err != nil {
		t.Fatal(err)
	}

	plan, err := b.deployer.Plan(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.LastRun != nil || !plan.Deployed {
		t.Fatalf("the run should be purged and the service still deployed: last run %+v, deployed %v", plan.LastRun, plan.Deployed)
	}
	active, latest := plan.ActiveRelease, plan.LatestRelease
	if active == nil || active.State != deploy.ReleaseActive || active.Number != 1 || latest == nil || latest.Number != 1 {
		t.Fatalf("active %+v, latest %+v", active, latest)
	}
	if active.RunID != "" {
		t.Fatalf("the active release still points at a purged run: %+v", active)
	}
}

// Une montée qu'une version d'avant a laissée en attente ne tient plus le
// plan : « en cours » se lit dans la dernière version, et la ligne ancienne
// n'est jamais close après coup.
func TestR_D2_8_AnOldPendingUpdateNeitherHoldsThePlanNorGetsWritten(t *testing.T) {
	b := newHistBench(t)
	b.deployed(t)
	stale := oldUpdate(b.now)
	stale.RunID, stale.State, stale.Reason = "run-still-pending", "pending", ""
	stale.RequestedAt, stale.SettledAt = b.now.Unix(), sql.NullInt64{}
	b.seedOldUpdate(t, stale)

	run := b.upgrading(t, "app", "29.0.5")
	b.report(t, run.ID, agentwire.ActionSucceeded, "")
	b.report(t, stale.RunID, agentwire.ActionFailed, agentwire.ReasonRolledBackVersion)

	if rows := b.updateRows(t); len(rows) != 1 || rows[0] != stale {
		t.Fatalf("the old pending line was written: %+v", rows)
	}
	if len(b.alerts.rolledBack) != 0 {
		t.Fatalf("a report on an old line raised %+v", b.alerts.rolledBack)
	}

	plan, err := b.deployer.Plan(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	active, latest := plan.ActiveRelease, plan.LatestRelease
	if active == nil || latest == nil || latest.State != deploy.ReleaseActive || latest.RunID != run.ID {
		t.Fatalf("active %+v, latest %+v", active, latest)
	}
}

// Un simple redéploiement (docker.update sans montée) qui échoue n'est pas
// une montée revenue : ni alerte, ni audit de retour, ni ligne ancienne.
// Sans service_updates, la montée se reconnaît autrement (P1) : ce test
// garde qu'un échec de Compose n'en devient pas une.
func TestR_D2_8_AFailedPlainRedeployIsNotAnUpgradeThatWentBack(t *testing.T) {
	b := newHistBench(t)
	b.deployed(t)
	definition := b.service.Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].Version = "29.0.5"
		}
	}
	if _, err := b.directory.UpdateService(asRaph(), b.service.ID, definition); err != nil {
		t.Fatal(err)
	}

	run, err := b.deployer.Redeploy(asRaph(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run.ID, agentwire.ActionFailed, agentwire.ReasonComposeFailed)

	if rows := b.updateRows(t); len(rows) != 0 {
		t.Fatalf("service_updates was written: %+v", rows)
	}
	if len(b.alerts.rolledBack) != 0 || len(b.alerts.updated) != 0 || len(b.rolledBackEvents(t)) != 0 {
		t.Fatalf("a plain redeploy raised %+v %v", b.alerts.rolledBack, b.alerts.updated)
	}
	if got := b.unitOf(t, "app").Version; got != "29.0.5" {
		t.Fatalf("a failed plain redeploy keeps the declaration, it says %q", got)
	}
}
