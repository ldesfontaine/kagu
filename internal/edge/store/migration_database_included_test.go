package store

import (
	"context"
	"testing"
)

// openBeforeDatabaseIncluded joue toutes les migrations présentes sauf la 075 et
// la 082, qui refait la table que la 075 étend.
func openBeforeDatabaseIncluded(t *testing.T) *DB {
	t.Helper()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version != databaseIncludedVersion && version != externalSFTPVersion {
			if err := db.apply(context.Background(), name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db
}

// La 075 refait restic_backups pour y admettre la portée « database » : les
// sauvegardes d'avant et leur historique se relisent à l'identique, aucune
// destination n'est décochée, et la portée nouvelle ne se pose que sous sa forme
// (la machine Kagu, une destination, sans service ni invité).
func TestMigration075_KeepsTheBackupsAndAdmitsTheDatabaseScope(t *testing.T) {
	db := openBeforeDatabaseIncluded(t)
	exec(t, db, `INSERT INTO machines (id, name, hostname, created_at) VALUES ('local', 'kagu', 'kagu', 1)`)
	exec(t, db, `INSERT INTO external_destinations (id, name, created_at) VALUES ('dst1', 'coffre', 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_a', 'local', 'nextcloud', 'application', 'container', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO restic_backups (id, name, source_machine_id, scope, service_id, destination_id, repo_user, keep_weekly, created_at)
		VALUES ('rb1', 'nextcloud', 'local', 'service', 'svc_a', 'dst1', 'local', 8, 1)`)
	exec(t, db, `INSERT INTO restic_runs (backup_id, run_id, finished_at, state, path, path_reason, bytes_added, parts) VALUES ('rb1', 'run0', 1, 'succeeded', '', '', 0, '[]')`)
	before := text(t, db, `SELECT json_array(id, name, scope, service_id, destination_id, keep_weekly) FROM restic_backups`)

	if err := db.apply(context.Background(), "075_database_included.sql", databaseIncludedVersion); err != nil {
		t.Fatal(err)
	}

	if got := text(t, db, `SELECT json_array(id, name, scope, service_id, destination_id, keep_weekly) FROM restic_backups`); got != before {
		t.Errorf("la sauvegarde a changé :\n%s\n%s", before, got)
	}
	if n := count(t, db, `SELECT count(*) FROM restic_runs`); n != 1 {
		t.Errorf("l'historique est parti avec la reconstruction : %d ligne(s)", n)
	}
	if n := count(t, db, `SELECT count(*) FROM external_destinations WHERE database_included = 1`); n != 1 {
		t.Errorf("la destination d'avant n'est pas cochée d'office : %d", n)
	}
	exec(t, db, `INSERT INTO restic_backups (id, name, source_machine_id, scope, destination_id, repo_user, created_at)
		VALUES ('rb2', 'base', 'local', 'database', 'dst1', 'local', 1)`)
	for name, query := range map[string]string{
		"avec un service":        `INSERT INTO restic_backups (id, name, source_machine_id, scope, service_id, destination_id, repo_user, created_at) VALUES ('rb3', 'b3', 'local', 'database', 'svc_a', 'dst1', 'local', 1)`,
		"avec un invité":         `INSERT INTO restic_backups (id, name, source_machine_id, scope, vmid, guest_type, destination_id, repo_user, created_at) VALUES ('rb4', 'b4', 'local', 'database', 101, 'qemu', 'dst1', 'local', 1)`,
		"sans destination":       `INSERT INTO restic_backups (id, name, source_machine_id, scope, repo_user, created_at) VALUES ('rb5', 'b5', 'local', 'database', 'local', 1)`,
		"deux fois chez la même": `INSERT INTO restic_backups (id, name, source_machine_id, scope, destination_id, repo_user, created_at) VALUES ('rb6', 'b6', 'local', 'database', 'dst1', 'local', 1)`,
		"une portée inconnue":    `INSERT INTO restic_backups (id, name, source_machine_id, scope, destination_id, repo_user, created_at) VALUES ('rb7', 'b7', 'local', 'volume', 'dst1', 'local', 1)`,
	} {
		if _, err := db.sql.Exec(query); err == nil {
			t.Errorf("la base accepte une portée « database » %s", name)
		}
	}
}
