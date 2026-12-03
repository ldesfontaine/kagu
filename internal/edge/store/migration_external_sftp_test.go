package store

import (
	"context"
	"testing"
)

// openBeforeExternalSFTP joue toutes les migrations présentes sauf la 082.
func openBeforeExternalSFTP(t *testing.T) *DB {
	t.Helper()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version != externalSFTPVersion {
			if err := db.apply(context.Background(), name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db
}

// La 082 refait external_destinations pour y admettre le genre « sftp » : la
// destination S3 d'avant, ses sources, ses exclusions et ses sauvegardes se
// relisent à l'identique, et rien n'est parti par cascade.
func TestMigration082_KeepsTheDestinationsAndAdmitsSFTP(t *testing.T) {
	db := openBeforeExternalSFTP(t)
	exec(t, db, `INSERT INTO machines (id, name, hostname, created_at) VALUES ('local', 'kagu', 'kagu', 1)`)
	exec(t, db, `INSERT INTO external_destinations (id, name, created_at, kind, endpoint, bucket, region, prefix, keep_daily, database_included, locked, scoped, unlocked_reason)
		VALUES ('dst1', 'coffre', 1, 's3', 'https://s3.example.org', 'seau', 'eu-west-1', 'kagu', 5, 0, 1, 0, 'x')`)
	exec(t, db, `INSERT INTO external_sources (destination_id, machine_id, repo_path, access_key) VALUES ('dst1', 'local', 'kagu/kagu-local', 'sealed')`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_a', 'local', 'nextcloud', 'application', 'container', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO external_exclusions (destination_id, service_id, created_by, created_at) VALUES ('dst1', 'svc_a', 'op', 1)`)
	exec(t, db, `INSERT INTO restic_backups (id, name, source_machine_id, scope, service_id, destination_id, repo_user, created_at)
		VALUES ('rb1', 'nextcloud', 'local', 'service', 'svc_a', 'dst1', 'local', 1)`)
	exec(t, db, `INSERT INTO restic_runs (backup_id, run_id, finished_at, state, path, path_reason, bytes_added, parts) VALUES ('rb1', 'run0', 1, 'succeeded', '', '', 0, '[]')`)
	const destination = `SELECT json_array(id, name, created_at, kind, endpoint, bucket, region, prefix, keep_daily, keep_weekly, keep_monthly, database_included, locked, scoped, single_machine, unlocked_reason) FROM external_destinations`
	before := text(t, db, destination)

	if err := db.apply(context.Background(), "082_external_sftp.sql", externalSFTPVersion); err != nil {
		t.Fatal(err)
	}

	if got := text(t, db, destination); got != before {
		t.Errorf("la destination a changé :\n%s\n%s", before, got)
	}
	for _, table := range []string{"external_sources", "external_exclusions", "restic_backups", "restic_runs"} {
		if n := countRows(t, db, table); n != 1 {
			t.Errorf("%s : %d ligne(s) après la 082, une attendue", table, n)
		}
	}
	if got := text(t, db, `SELECT sftp_host_key_fp || '|' || (SELECT sftp_public_key FROM external_sources)  FROM external_destinations`); got != "|" {
		t.Errorf("rien n'est épinglé d'office : %q", got)
	}
	exec(t, db, `INSERT INTO external_destinations (id, name, created_at, kind, endpoint) VALUES ('dst2', 'chez-moi', 1, 'sftp', 'sftp.example.org')`)
	if _, err := db.sql.Exec(`INSERT INTO external_destinations (id, name, created_at, kind) VALUES ('dst3', 'autre', 1, 'ftp')`); err == nil {
		t.Error("la base accepte un genre de destination inconnu")
	}
	if _, err := db.sql.Exec(`UPDATE external_destinations SET locked = 1 WHERE id = 'dst2'`); err == nil {
		t.Error("la base accepte une destination SFTP verrouillée")
	}
	exec(t, db, `UPDATE external_destinations SET locked = 0 WHERE id = 'dst2'`)
	if _, err := db.sql.Exec(`INSERT INTO external_destinations (id, name, created_at) VALUES ('dst4', 'coffre', 1)`); err == nil {
		t.Error("le nom d'une destination n'est plus unique")
	}
	exec(t, db, `DELETE FROM external_destinations WHERE id = 'dst1'`)
	if n := countRows(t, db, "external_sources") + countRows(t, db, "restic_backups"); n != 0 {
		t.Errorf("les liens vers la destination ne cascadent plus : %d ligne(s)", n)
	}
}
