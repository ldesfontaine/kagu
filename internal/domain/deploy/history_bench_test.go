package deploy_test

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le banc d'un seul historique écrit (R-D2-8). Il branche la base,
// l'annuaire, la machine, l'action (avec un faux moteur d'alertes) et le
// déploiement comme cmd/kagu/components.go : ce que la montée écrit se lit
// dans la base. Une seconde connexion à la même base lit et sème
// service_updates sans passer par le store, qui ne l'écrit plus. Ses noms
// (hist…) ne croisent ni le banc de T06-16 (release…) ni celui de T06-18
// (net…).

const histMachineID = "33333333-4444-4555-8666-777777777777"

// histPusher tient lieu du flux de l'agent : il prend tout ce qui part.
type histPusher struct{}

func (histPusher) Command(string, agentwire.Command) error { return nil }

// histRollback : une alerte « montée revenue », telle qu'action la lève.
type histRollback struct {
	serviceID, serviceName, unitFrom, unitTo string
	failed, late                             bool
	journal                                  []string
}

// histAlerter tient lieu du moteur des alertes : il garde ce qu'on lui dit
// des services, rien des agents.
type histAlerter struct {
	rolledBack []histRollback
	updated    []string
}

func (a *histAlerter) AgentRolledBack(context.Context, string, string, string, string, bool) {}
func (a *histAlerter) AgentUpdated(context.Context, string)                                  {}

func (a *histAlerter) ServiceRolledBack(_ context.Context, serviceID, serviceName, _, _, fromVersion, toVersion string, failed, late bool, journal []string) {
	a.rolledBack = append(a.rolledBack, histRollback{
		serviceID: serviceID, serviceName: serviceName, unitFrom: fromVersion, unitTo: toVersion,
		failed: failed, late: late, journal: journal,
	})
}

func (a *histAlerter) ServiceUpdated(_ context.Context, serviceID string) {
	a.updated = append(a.updated, serviceID)
}

// histOffering est l'annuaire vrai, sauf la version proposée : le constat
// d'image d'un agent n'est pas ce que ce banc éprouve.
type histOffering struct {
	*directory.Directory
	offered map[string]string
}

func (o *histOffering) OfferedVersion(_ context.Context, unitID string) (string, string, bool, error) {
	version, found := o.offered[unitID]
	return version, "", found, nil
}

type histBench struct {
	db        *store.DB
	raw       *sql.DB
	machines  *machine.Service
	session   *machine.Session
	directory *directory.Directory
	offering  *histOffering
	actions   *action.Service
	deployer  *deploy.Service
	alerts    *histAlerter
	now       time.Time
	service   directory.Service
}

func newHistBench(t *testing.T) *histBench {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	root, db := storetest.OpenWithStateDir(t)
	b := &histBench{db: db, now: time.Now().UTC().Truncate(time.Second), alerts: &histAlerter{}}
	clock := func() time.Time { return b.now }

	raw, err := sql.Open("sqlite", "file:"+filepath.Join(root.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	b.raw = raw

	b.machines = machine.New(b.db, machine.NewSessions(), logger)
	b.machines.SetClock(clock)
	enrolled := storetest.EnrollMachine(t, b.machines, histMachineID, "vps-nantes-1")
	session, err := b.machines.Connect(ctx, enrolled, "192.0.2.3", "v0.0.1", "observe,docker.deploy,docker.update", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.session = session
	t.Cleanup(func() { b.machines.Disconnect(b.session) })
	storetest.AnnounceKinds(t, b.machines, enrolled.Agent.ID)
	if err := b.machines.NoteRootDir(ctx, session.AgentID, "/srv/apps"); err != nil {
		t.Fatal(err)
	}
	// L'agent sait revenir seul à la version d'avant : sans cela, la montée
	// est refusée (deploy.rollback_unavailable).
	if err := b.machines.NoteServiceRollbackVersion(ctx, session.AgentID, "1"); err != nil {
		t.Fatal(err)
	}

	journal := audit.New(b.db, logger)
	b.directory = directory.New(b.db, logger)
	b.directory.SetAuditor(journal)
	b.offering = &histOffering{Directory: b.directory, offered: map[string]string{}}
	b.actions = action.New(b.db, b.machines, logger)
	b.actions.SetClock(clock)
	b.actions.SetAuditor(journal)
	b.actions.SetAlerter(b.alerts)
	b.actions.SetKey(action.GenerateKey())
	b.actions.SetCommander(histPusher{})
	b.deployer = deploy.New(b.db, b.offering, b.machines, b.db, b.db, b.actions, logger)
	b.actions.SetServiceUpdates(b.deployer)
	b.actions.SetServiceLives(b.deployer)

	project, err := b.directory.CreateProject(ctx, directory.ProjectDefinition{Name: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	b.service, err = b.directory.CreateService(asRaph(), directory.ServiceDefinition{
		MachineID: histMachineID, Name: "nextcloud", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "nextcloud", EnvironmentID: project.Environments[0].ID,
		Units: []directory.UnitDefinition{
			{Name: "app", Image: "nextcloud", Version: "29.0.4", Ports: []string{"8080:80"}},
			{Name: "db", Image: "postgres", Version: "16.4"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func asRaph() context.Context {
	return audit.WithActor(context.Background(), audit.Operator("raph"))
}

// report fait parler l'agent : le résultat d'un run, comme le signal le porte.
func (b *histBench) report(t *testing.T, runID string, state agentwire.ActionState, reason string, journal ...string) {
	t.Helper()
	var captures []agentwire.LogCapture
	if len(journal) > 0 {
		captures = []agentwire.LogCapture{{Unit: "app", Reason: agentwire.CaptureRolledBack, CapturedAt: b.now.Unix(), Lines: journal, Masking: agentwire.CaptureMaskingEnv}}
	}
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: runID, State: state, Reason: reason, LogCaptures: captures}}}
	agentCtx := audit.WithActor(context.Background(), audit.Agent(histMachineID))
	if err := b.actions.Record(agentCtx, histMachineID, report); err != nil {
		t.Fatal(err)
	}
}

// deployed : le premier « Déployer », réussi.
func (b *histBench) deployed(t *testing.T) action.Run {
	t.Helper()
	run, err := b.deployer.Deploy(asRaph(), b.service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.report(t, run.ID, agentwire.ActionSucceeded, "")
	return run
}

// upgrading : « Passer à » cette version pour l'unité ; l'ordre est parti,
// l'agent n'a encore rien dit.
func (b *histBench) upgrading(t *testing.T, unitName, version string) action.Run {
	t.Helper()
	unitID := b.unitOf(t, unitName).ID
	b.offering.offered[unitID] = version
	run, err := b.deployer.Upgrade(asRaph(), unitID, version)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// unitOf relit une unité du service dans la base.
func (b *histBench) unitOf(t *testing.T, name string) directory.Unit {
	t.Helper()
	service, err := b.db.GetDeclaredService(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range service.Units {
		if unit.Name == name {
			return unit
		}
	}
	t.Fatalf("no unit %q", name)
	return directory.Unit{}
}

// timeOut avance l'horloge au-delà de la durée d'un ordre long et laisse le
// serveur couper ce que l'agent a accepté sans le finir.
func (b *histBench) timeOut(t *testing.T) {
	t.Helper()
	b.now = b.now.Add(action.MaxRunDuration + time.Minute)
	if err := b.actions.Timeout(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// histUpdateRow : une ligne de service_updates, telle qu'une version
// d'avant l'a écrite.
type histUpdateRow struct {
	RunID       string
	UnitName    string
	FromVersion string
	ToVersion   string
	State       string
	Reason      string
	RequestedAt int64
	SettledAt   sql.NullInt64
}

// seedOldUpdate écrit une montée comme l'aurait fait une version d'avant,
// pour ce service.
func (b *histBench) seedOldUpdate(t *testing.T, row histUpdateRow) {
	t.Helper()
	unit := b.unitOf(t, row.UnitName)
	_, err := b.raw.Exec(`
		INSERT INTO service_updates (run_id, service_id, machine_id, unit_id, unit_name, from_version, to_version, state, reason, requested_at, settled_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.RunID, b.service.ID, histMachineID, unit.ID, row.UnitName, row.FromVersion, row.ToVersion, row.State, row.Reason,
		row.RequestedAt, row.SettledAt)
	if err != nil {
		t.Fatal(err)
	}
}

// updateRows rend toutes les lignes de service_updates, dans l'ordre
// d'écriture.
func (b *histBench) updateRows(t *testing.T) []histUpdateRow {
	t.Helper()
	rows, err := b.raw.Query(`
		SELECT run_id, unit_name, from_version, to_version, state, reason, requested_at, settled_at
		FROM service_updates ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var found []histUpdateRow
	for rows.Next() {
		var row histUpdateRow
		if err := rows.Scan(&row.RunID, &row.UnitName, &row.FromVersion, &row.ToVersion, &row.State, &row.Reason, &row.RequestedAt, &row.SettledAt); err != nil {
			t.Fatal(err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// rolledBackEvents rend les événements d'audit « montée revenue ».
func (b *histBench) rolledBackEvents(t *testing.T) []audit.Event {
	t.Helper()
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 50, ObjectKind: audit.ObjectAction})
	if err != nil {
		t.Fatal(err)
	}
	var found []audit.Event
	for _, event := range events {
		if event.Action == audit.ActionRolledBack {
			found = append(found, event)
		}
	}
	return found
}

// oldUpdate : la montée qu'une version d'avant a laissée, revenue et close.
func oldUpdate(at time.Time) histUpdateRow {
	return histUpdateRow{
		RunID: "run-before-t0623", UnitName: "app", FromVersion: "28.0.9", ToVersion: "29.0.0",
		State: "rolled_back", Reason: agentwire.ReasonRolledBackVersion,
		RequestedAt: at.Add(-48 * time.Hour).Unix(), SettledAt: sql.NullInt64{Int64: at.Add(-47 * time.Hour).Unix(), Valid: true},
	}
}

// releases rend les versions du service, du rang le plus haut au plus bas.
func (b *histBench) releases(t *testing.T) []deploy.Release {
	t.Helper()
	releases, err := b.deployer.Releases(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	return releases
}
