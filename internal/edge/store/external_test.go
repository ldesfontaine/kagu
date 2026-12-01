package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/seal"
)

// Le schéma et les colonnes scellées de la destination S3. Les valeurs
// ci-dessous sont des faux secrets : le test les cherche en clair.
const (
	witnessRecoveryKey = "recovery-key-witness-5c1e90ab"        // gitleaks:allow -- faux secret de test
	witnessAccessKey   = "AKIAWITNESS0T0906ACCESS"              // gitleaks:allow -- faux secret de test
	witnessSecretKey   = "secret-key-witness-77d2b3f01a9c4e55"  // gitleaks:allow -- faux secret de test
	witnessRepoSecret  = "repo-password-witness-a41b8c0d92e7f3" // gitleaks:allow -- faux secret de test
)

// insertExternalDestination est LE point où ce fichier connaît les colonnes
// NOT NULL de external_destinations (rubrique 5 de la fiche E3). Le code
// l'ajuste si sa migration en exige d'autres.
func insertExternalDestination(t *testing.T, db *DB, id string) {
	t.Helper()
	sealed := db.sealer.Seal(witnessRecoveryKey, seal.Scope{Table: "external_destinations", Column: "recovery_key", Row: id})
	exec(t, db, `INSERT INTO external_destinations
		(id, name, kind, endpoint, bucket, region, prefix, recovery_key, keep_daily, keep_weekly, keep_monthly, created_at)
		VALUES (?, ?, 's3', 'https://s3.example.test', 'kagu-bucket', 'eu-west-1', 'kagu', ?, 7, 4, 6, 1)`,
		id, "dest-"+id, sealed)
}

// insertExternalSource écrit une ligne de external_sources, ses trois
// secrets scellés pour leur ligne comme le fera le code.
func insertExternalSource(t *testing.T, db *DB, destinationID, machineID string) {
	t.Helper()
	row := externalSourceRow(destinationID, machineID)
	seals := func(column, plain string) string {
		return db.sealer.Seal(plain, seal.Scope{Table: "external_sources", Column: column, Row: row})
	}
	exec(t, db, `INSERT INTO external_sources (destination_id, machine_id, repo_path, access_key, secret_key, repo_password)
		VALUES (?, ?, 'kagu/vps', ?, ?, ?)`, destinationID, machineID,
		seals("access_key", witnessAccessKey), seals("secret_key", witnessSecretKey), seals("repo_password", witnessRepoSecret))
}

func insertMachines(t *testing.T, db *DB, ids ...string) {
	t.Helper()
	for _, id := range ids {
		exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, ?, 1)`, id, "vps-"+id)
	}
}

func columnsOf(t *testing.T, db *DB, table string) map[string]string {
	t.Helper()
	rows, err := db.sql.QueryContext(context.Background(), `SELECT name, type FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := map[string]string{}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			t.Fatal(err)
		}
		columns[name] = strings.ToUpper(kind)
	}
	return columns
}

// R-E3-5, R-SAUV-1 : les trois tables de la rubrique 5 existent, avec les
// colonnes que la fiche nomme.
func TestR_SAUV_1_ExternalTablesExist(t *testing.T) {
	db := openTestDB(t)
	want := map[string][]string{
		"external_destinations": {"id", "name", "kind", "endpoint", "bucket", "region", "prefix", "recovery_key",
			"keep_daily", "keep_weekly", "keep_monthly", "created_at", "tested_at", "test_state", "test_reason"},
		"external_sources":    {"destination_id", "machine_id", "repo_path", "access_key", "secret_key", "repo_password", "provisioned_at", "last_state", "last_reason"},
		"external_exclusions": {"destination_id", "service_id", "created_by", "created_at"},
	}
	for table, names := range want {
		columns := columnsOf(t, db, table)
		if len(columns) == 0 {
			t.Errorf("la table %s n'existe pas", table)
			continue
		}
		for _, name := range names {
			if _, ok := columns[name]; !ok {
				t.Errorf("%s n'a pas la colonne %s", table, name)
			}
		}
	}
}

// R-E3-5 : chaque secret d'une destination est une ligne de secretColumns
// (brique B-8) : une colonne scellée de plus ne se déclare qu'ici.
func TestR_E3_5_ExternalSecretsAreListedAsSealedColumns(t *testing.T) {
	listed := map[string]bool{}
	for _, column := range secretColumns {
		listed[column.table+"."+column.column] = true
	}
	for _, name := range []string{
		"external_destinations.recovery_key",
		"external_sources.access_key", "external_sources.secret_key", "external_sources.repo_password",
	} {
		if !listed[name] {
			t.Errorf("%s n'est pas dans secretColumns : elle serait lue et écrite en clair par erreur", name)
		}
	}
}

// R-E3-5 : les secrets d'une destination et d'une source s'ouvrent avec la
// clé du serveur, pour leur ligne seulement ; une rotation de clé les
// rescelle tous ; un chiffré recopié sur une autre ligne ne s'ouvre pas.
func TestR_E3_5_ExternalSecretsAreBoundToTheirRow(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	insertMachines(t, db, "m1", "m2")
	insertExternalDestination(t, db, "dst1")
	insertExternalSource(t, db, "dst1", "m1")
	insertExternalSource(t, db, "dst1", "m2")
	if err := db.VerifySealedSecrets(ctx); err != nil {
		t.Fatalf("les secrets posés comme le code les posera ne s'ouvrent pas : %v", err)
	}

	rotating := db.sealer.(*seal.Keyring).WithNewKey()
	db.SetSealer(rotating)
	resealed, err := db.ResealSecrets(ctx)
	if err != nil || resealed < 7 {
		t.Fatalf("rescellés : %d, %v (1 clé de secours + 2 sources de 3 secrets = 7 au moins)", resealed, err)
	}

	// Un chiffré d'une source copié sur celle d'une autre machine : refusé.
	exec(t, db, `UPDATE external_sources SET secret_key = (SELECT secret_key FROM external_sources WHERE machine_id = 'm1') WHERE machine_id = 'm2'`)
	if err := db.VerifySealedSecrets(ctx); !errors.Is(err, ErrSecretUnreadable) {
		t.Fatalf("un secret recopié sur une autre ligne s'ouvre : %v", err)
	}
}

// R-E3-5, critère 2 : après des écritures, aucune valeur sensible n'est en
// clair dans le fichier de la base ; les quatre colonnes ne portent que du
// scellé. (Le scénario complet, route comprise, est dans l'e2e du PREP.)
func TestR_E3_5_NothingSensibleIsStoredInTheClear(t *testing.T) {
	db := openTestDB(t)
	insertMachines(t, db, "m1")
	insertExternalDestination(t, db, "dst1")
	insertExternalSource(t, db, "dst1", "m1")
	for _, probe := range []struct{ name, query string }{
		{"recovery_key", `SELECT recovery_key FROM external_destinations`},
		{"access_key", `SELECT access_key FROM external_sources`},
		{"secret_key", `SELECT secret_key FROM external_sources`},
		{"repo_password", `SELECT repo_password FROM external_sources`},
	} {
		if value := rawColumn(t, db, probe.query); !seal.IsSealed(value) {
			t.Errorf("%s est stockée en clair : %q", probe.name, value)
		}
	}
	for _, table := range []string{"external_destinations", "external_sources", "external_exclusions"} {
		for column := range columnsOf(t, db, table) {
			for _, witness := range []string{witnessRecoveryKey, witnessAccessKey, witnessSecretKey, witnessRepoSecret} {
				var found int
				query := `SELECT COUNT(*) FROM ` + table + ` WHERE instr(CAST(` + column + ` AS TEXT), ?) > 0` // #nosec G202 -- noms lus du schéma.
				if err := db.sql.QueryRowContext(context.Background(), query, witness).Scan(&found); err != nil {
					t.Fatal(err)
				}
				if found != 0 {
					t.Errorf("%s.%s contient %q en clair", table, column, witness)
				}
			}
		}
	}
}

// R-SAUV-1 : une source par machine et par destination ; une exclusion par
// service et par destination ; l'exclusion part avec son service.
func TestR_SAUV_1_ExclusionsAndSourcesAreUniqueAndFollowTheirService(t *testing.T) {
	db := openTestDB(t)
	insertMachines(t, db, "m1")
	insertExternalDestination(t, db, "dst1")
	insertExternalSource(t, db, "dst1", "m1")
	if _, err := db.sql.Exec(`INSERT INTO external_sources (destination_id, machine_id, repo_path) VALUES ('dst1', 'm1', 'kagu/vps')`); err == nil {
		t.Error("une seconde ligne pour la même machine et la même destination est admise")
	}

	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, declared_by, created_at, updated_at)
		VALUES ('svc_a', 'm1', 'ghost', '', 'application', 'container', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO external_exclusions (destination_id, service_id, created_by, created_at) VALUES ('dst1', 'svc_a', 'lucas', 1)`)
	if _, err := db.sql.Exec(`INSERT INTO external_exclusions (destination_id, service_id, created_by, created_at) VALUES ('dst1', 'svc_a', 'lucas', 2)`); err == nil {
		t.Error("deux exclusions du même service pour la même destination")
	}
	exec(t, db, `DELETE FROM declared_services WHERE id = 'svc_a'`)
	if left := count(t, db, `SELECT COUNT(*) FROM external_exclusions`); left != 0 {
		t.Errorf("%d exclusion(s) survivent à leur service : ON DELETE CASCADE manque", left)
	}
}

// R-E3-18 : environments.backup, vraie par défaut, jamais nulle ; les
// environnements d'avant la migration restent sauvegardés.
func TestR_E3_18_EnvironmentBackupIsTrueByDefault(t *testing.T) {
	db := openTestDB(t)
	columns := columnsOf(t, db, "environments")
	if _, ok := columns["backup"]; !ok {
		t.Fatal("environments n'a pas la colonne backup")
	}
	exec(t, db, `INSERT INTO projects (id, name, title, slug, created_at, updated_at) VALUES ('prj_a', 'blog', 'Blog', 'blog', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_prod', 'prj_a', 'production', 1, 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_pre', 'prj_a', 'preprod', 0, 1, 1)`)
	for _, id := range []string{"env_prod", "env_pre"} {
		if got := count(t, db, `SELECT backup FROM environments WHERE id = ?`, id); got != 1 {
			t.Errorf("%s : backup = %d à la création, il faut 1", id, got)
		}
	}
	if _, err := db.sql.Exec(`UPDATE environments SET backup = 2 WHERE id = 'env_pre'`); err == nil {
		t.Error("backup = 2 est admis : un CHECK (backup IN (0, 1)) manque")
	}
	if _, err := db.sql.Exec(`UPDATE environments SET backup = NULL WHERE id = 'env_pre'`); err == nil {
		t.Error("backup = NULL est admis : la colonne est NOT NULL")
	}
}

// R-E3-18 : la migration ne décoche personne. Une installation d'avant
// (environnements déjà posés par la 061) garde tous ses environnements
// sauvegardés : on joue ici les migrations qui suivent la 061.
func TestR_E3_18_ExistingEnvironmentsStayBackedUp(t *testing.T) {
	db := migrateBeforeEnvironments(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, name := range names {
		if version := migrationVersion(name); version > 61 {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	if total := count(t, db, `SELECT COUNT(*) FROM environments`); total == 0 {
		t.Fatal("le banc n'a posé aucun environnement : le test ne voit plus rien")
	}
	if off := count(t, db, `SELECT COUNT(*) FROM environments WHERE backup <> 1`); off != 0 {
		t.Errorf("%d environnement(s) décoché(s) par la migration", off)
	}
}

// Garde de lecture : les noms de colonnes de secretColumns pour les tables
// externes sont ceux du schéma (une faute de frappe ferait lire une colonne
// qui n'existe pas au démarrage).
func TestR_E3_5_ExternalSecretColumnsExistInTheSchema(t *testing.T) {
	db := openTestDB(t)
	for _, column := range secretColumns {
		if !strings.HasPrefix(column.table, "external_") {
			continue
		}
		columns := columnsOf(t, db, column.table)
		if _, ok := columns[column.column]; !ok {
			t.Errorf("secretColumns nomme %s.%s, absente du schéma", column.table, column.column)
		}
	}
	if !slices.ContainsFunc(secretColumns, func(c secretColumn) bool { return strings.HasPrefix(c.table, "external_") }) {
		t.Error("secretColumns n'a aucune ligne external_* : voir TestR_E3_5_ExternalSecretsAreListedAsSealedColumns")
	}
}
