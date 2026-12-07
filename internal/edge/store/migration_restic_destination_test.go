package store

import (
	"context"
	"strings"
	"testing"
)

const resticDestinationVersion = 64

// externalDestinationsVersion : la 068 étend la table que la 064 pose ; elle la
// suit, comme la 064 suit celles de la 032. La 074 (verdict de « Tester »)
// étend à son tour les tables de la 068.
const (
	externalDestinationsVersion = 68
	externalVerdictVersion      = 74
)

// isExternalDestinationMigration : la 064 et celles qui étendent ses tables ;
// une base « d'avant la 064 » ne les a pas.
func isExternalDestinationMigration(version int) bool {
	return version == resticDestinationVersion || version == externalDestinationsVersion || version == externalVerdictVersion || version == databaseIncludedVersion || version == externalSFTPVersion
}

// databaseIncludedVersion : la 075 refait restic_backups après la 064 et étend la
// table des destinations de la 068 ; elle les suit.
const databaseIncludedVersion = 75

// externalSFTPVersion : la 082 refait la table des destinations de la 064 et
// étend celle des sources de la 068 ; elle les suit.
const externalSFTPVersion = 82

// openBeforeResticDestination joue toutes les migrations présentes sauf la
// 064, sans supposer lesquelles existent avant elle.
func openBeforeResticDestination(t *testing.T) *DB {
	t.Helper()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); !isExternalDestinationMigration(version) {
			if err := db.apply(context.Background(), name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db
}

func applyResticDestination(t *testing.T, db *DB) {
	t.Helper()
	if err := db.apply(context.Background(), "064_restic_backups_destination.sql", resticDestinationVersion); err != nil {
		t.Fatal(err)
	}
}

// La 064 sur une base qui a des sauvegardes de service et d'invité avec leur
// historique : tout se relit à l'identique, historique compris, et la
// reconstruction n'a rien vidé par cascade.
func TestMigration064_KeepsTheBackupsAndTheirHistory(t *testing.T) {
	ctx := context.Background()
	db := openBeforeResticDestination(t)
	exec(t, db, `INSERT INTO machines (id, name, hostname, created_at) VALUES ('pve-host', 'pve', 'pve', 1), ('nas-host', 'nas', 'nas', 1)`)
	exec(t, db, `INSERT INTO restic_targets (machine_id, requested_host, requested_port, requested_dir, requested_at) VALUES ('nas-host', '192.0.2.10', 8000, '/srv/restic', 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_a', 'pve-host', 'nextcloud', 'application', 'container', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO restic_backups (id, name, source_machine_id, scope, vmid, guest_type, target_machine_id, repo_user, keep_daily,
		created_at, last_run_id, last_state, last_path, last_path_reason, last_bytes_added, last_finished_at, last_success_at, last_parts)
		VALUES ('rb1', 'docker1', 'pve-host', 'vm', 101, 'qemu', 'nas-host', 'pve-host', 14, 1, 'run1', 'succeeded', 'direct', 'reachable', 42, 2, 2, '[{"kind":"folder"}]')`)
	exec(t, db, `INSERT INTO restic_backups (id, name, source_machine_id, scope, service_id, target_machine_id, repo_user, keep_weekly, created_at)
		VALUES ('rb2', 'nextcloud', 'pve-host', 'service', 'svc_a', 'nas-host', 'pve-host', 8, 1)`)
	exec(t, db, `INSERT INTO restic_runs (backup_id, run_id, finished_at, state, path, path_reason, bytes_added, parts) VALUES
		('rb1', 'run1', 2, 'succeeded', 'direct', 'reachable', 42, '[{"kind":"folder"}]'), ('rb2', 'run0', 1, 'failed', '', '', 0, '[]')`)

	columns := `id, name, source_machine_id, scope, vmid, guest_type, COALESCE(service_id, ''), target_machine_id, repo_user, schedule,
		keep_last, keep_daily, keep_weekly, keep_monthly, keep_yearly, created_at, last_run_id, last_state, last_path,
		last_path_reason, last_bytes_added, last_finished_at, last_success_at, last_parts`
	before := text(t, db, `SELECT group_concat(row, ';') FROM (SELECT json_array(`+columns+`) AS row FROM restic_backups ORDER BY id)`)
	runsBefore := text(t, db, `SELECT group_concat(row, ';') FROM (SELECT json_array(id, backup_id, run_id, finished_at, state, path, bytes_added, parts) AS row FROM restic_runs ORDER BY id)`)

	applyResticDestination(t, db)

	if got := text(t, db, `SELECT group_concat(row, ';') FROM (SELECT json_array(`+columns+`) AS row FROM restic_backups ORDER BY id)`); got != before {
		t.Errorf("les sauvegardes ont changé :\n%s\n%s", before, got)
	}
	if got := text(t, db, `SELECT group_concat(row, ';') FROM (SELECT json_array(id, backup_id, run_id, finished_at, state, path, bytes_added, parts) AS row FROM restic_runs ORDER BY id)`); got != runsBefore {
		t.Errorf("l'historique a changé :\n%s\n%s", runsBefore, got)
	}
	if n := count(t, db, `SELECT count(*) FROM restic_backups WHERE destination_id IS NOT NULL`); n != 0 {
		t.Errorf("%d sauvegardes ont une destination", n)
	}
	if n := count(t, db, `SELECT count(*) FROM external_destinations`); n != 0 {
		t.Errorf("%d destinations externes", n)
	}
	stored, err := db.GetResticBackup(ctx, "rb1")
	if err != nil || stored.TargetMachineName != "nas" || stored.DestinationID != "" || stored.LastSuccessAt.Unix() != 2 {
		t.Fatalf("sauvegarde relue : %+v %v", stored, err)
	}
	runs, err := db.ListRecentResticRuns(ctx, 7)
	if err != nil || len(runs["rb1"]) != 1 || len(runs["rb2"]) != 1 {
		t.Fatalf("historique relu : %+v %v", runs, err)
	}
}

// R-E3-1 : une sauvegarde vise une cible ou une destination, exactement un ;
// l'unicité par service vaut par cible et par destination.
func TestR_E3_1_ABackupHasExactlyOneTargetOrDestination(t *testing.T) {
	db := openBeforeResticDestination(t)
	applyResticDestination(t, db)
	exec(t, db, `INSERT INTO machines (id, name, hostname, created_at) VALUES ('pve-host', 'pve', 'pve', 1), ('nas-host', 'nas', 'nas', 1)`)
	exec(t, db, `INSERT INTO restic_targets (machine_id, requested_host, requested_port, requested_dir, requested_at) VALUES ('nas-host', '192.0.2.10', 8000, '/srv/restic', 1)`)
	exec(t, db, `INSERT INTO external_destinations (id, name, created_at) VALUES ('dst1', 'cloud', 1)`)
	insert := func(id, target, destination string) error {
		_, err := db.sql.Exec(`INSERT INTO restic_backups (id, name, source_machine_id, scope, vmid, guest_type, target_machine_id, destination_id, repo_user, created_at)
			VALUES (?, ?, 'pve-host', 'vm', 101, 'qemu', NULLIF(?, ''), NULLIF(?, ''), 'pve-host', 1)`, id, id, target, destination)
		return err
	}

	if err := insert("neither", "", ""); err == nil || !strings.Contains(err.Error(), "CHECK") {
		t.Errorf("ni cible ni destination acceptées : %v", err)
	}
	if err := insert("both", "nas-host", "dst1"); err == nil || !strings.Contains(err.Error(), "CHECK") {
		t.Errorf("cible et destination acceptées : %v", err)
	}
	if err := insert("target", "nas-host", ""); err != nil {
		t.Errorf("cible seule refusée : %v", err)
	}
	if err := insert("destination", "", "dst1"); err != nil {
		t.Errorf("destination seule refusée : %v", err)
	}
	if err := insert("twice-target", "nas-host", ""); err == nil {
		t.Error("le même invité vers la même cible deux fois accepté")
	}
	if err := insert("twice-destination", "", "dst1"); err == nil {
		t.Error("le même invité vers la même destination deux fois accepté")
	}
}
