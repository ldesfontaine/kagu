package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

const apiTokenEnvironmentsVersion = 97

const secondsPerDay = int64(24 * time.Hour / time.Second)

// openBeforeAPITokenEnvironments joue toutes les migrations présentes sauf la
// 097.
func openBeforeAPITokenEnvironments(t *testing.T) *DB {
	t.Helper()
	return openWithout(t, apiTokenEnvironmentsVersion)
}

func seedLegacyAPIToken(t *testing.T, db *DB, id, scope string, createdAt int64, expiresAt any, machinesLimited int) {
	t.Helper()
	exec(t, db, `INSERT INTO api_tokens (id, token_hash, token_prefix, scope, name, created_at, expires_at, machines_limited)
		VALUES (?, ?, 'kg_', ?, ?, ?, ?, ?)`, id, "hash-"+id, scope, id, createdAt, expiresAt, machinesLimited)
	exec(t, db, `INSERT INTO api_token_verbs (token_id, verb) VALUES (?, 'service.start')`, id)
}

// T11-03 : la 097 ne fait que resserrer. Aucun jeton n'est plus sans
// échéance ; une échéance au-delà de 90 jours est ramenée à 90 jours, jamais
// repoussée ; un jeton en écriture « partout » reçoit les machines du jour ;
// aucune portée n'est élargie, et les environnements et services ne sont
// remplis pour personne.
func TestMigration097_OnlyNarrowsTheTokens(t *testing.T) {
	db := openBeforeAPITokenEnvironments(t)
	now := time.Now().Unix()
	exec(t, db, `INSERT INTO machines (id, name, hostname, created_at) VALUES ('local', 'kagu', 'kagu', 1), ('m2', 'deux', 'deux', 1)`)
	seedLegacyAPIToken(t, db, "never", "write", now-secondsPerDay, nil, 0)
	seedLegacyAPIToken(t, db, "year", "read", now, now+365*secondsPerDay, 0)
	seedLegacyAPIToken(t, db, "yearsoon", "read", now-363*secondsPerDay, now+2*secondsPerDay, 0)
	seedLegacyAPIToken(t, db, "short", "write", now, now+30*secondsPerDay, 1)
	exec(t, db, `INSERT INTO api_token_machines (token_id, machine_id) VALUES ('short', 'm2')`)
	exec(t, db, `INSERT INTO api_token_guests (token_id, vmid) VALUES ('short', 200)`)
	exec(t, db, `UPDATE api_tokens SET guests_limited = 1 WHERE id = 'short'`)

	if err := db.apply(context.Background(), "097_api_token_environments.sql", apiTokenEnvironmentsVersion); err != nil {
		t.Fatal(err)
	}

	if n := count(t, db, `SELECT COUNT(*) FROM api_tokens WHERE expires_at IS NULL`); n != 0 {
		t.Errorf("%d jeton(s) sans échéance après la 097", n)
	}
	if _, err := db.sql.Exec(`INSERT INTO api_tokens (id, token_hash, token_prefix, name, created_at) VALUES ('x', 'x', 'x', 'x', 1)`); err == nil {
		t.Error("un jeton sans échéance s'écrit encore")
	}
	limit := now + 90*secondsPerDay + 60
	for _, id := range []string{"never", "year"} {
		got := int64(count(t, db, `SELECT expires_at FROM api_tokens WHERE id = ?`, id))
		if got < now+90*secondsPerDay-60 || got > limit {
			t.Errorf("%s : échéance à %d, 90 jours attendus", id, got-now)
		}
		if text(t, db, `SELECT narrowed_at IS NOT NULL FROM api_tokens WHERE id = ?`, id) != "1" {
			t.Errorf("%s : la page ne saura pas qu'il a été resserré", id)
		}
	}
	if got := int64(count(t, db, `SELECT expires_at FROM api_tokens WHERE id = 'yearsoon'`)); got != now+2*secondsPerDay {
		t.Errorf("yearsoon : l'échéance proche a été repoussée à %d", got-now)
	}
	if got := int64(count(t, db, `SELECT expires_at FROM api_tokens WHERE id = 'short'`)); got != now+30*secondsPerDay {
		t.Errorf("short : l'échéance a changé (%d)", got-now)
	}
	if text(t, db, `SELECT narrowed_at FROM api_tokens WHERE id = 'short'`) != "" {
		t.Error("short : rien n'a changé pour lui, la page ne doit rien dire")
	}

	if got := text(t, db, `SELECT group_concat(machine_id) FROM (SELECT machine_id FROM api_token_machines WHERE token_id = 'never' ORDER BY machine_id)`); got != "local,m2" {
		t.Errorf("never : machines %q, celles du jour attendues", got)
	}
	if n := count(t, db, `SELECT machines_limited FROM api_tokens WHERE id = 'never'`); n != 1 {
		t.Error("never : toujours partout")
	}
	if n := count(t, db, `SELECT machines_limited FROM api_tokens WHERE id = 'year'`); n != 0 {
		t.Error("year : un jeton en lecture n'a pas de machines à lister")
	}
	if got := text(t, db, `SELECT group_concat(machine_id) FROM api_token_machines WHERE token_id = 'short'`); got != "m2" {
		t.Errorf("short : sa liste a changé (%q)", got)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM api_token_guests WHERE token_id = 'short'`); n != 1 {
		t.Errorf("short : %d invité(s), un attendu", n)
	}

	if n := count(t, db, `SELECT COUNT(*) FROM api_token_verbs`); n != 4 {
		t.Errorf("%d verbe(s) après la 097, 4 attendus : la reconstruction a vidé par cascade", n)
	}
	for _, table := range []string{"api_token_environments", "api_token_services"} {
		if n := countRows(t, db, table); n != 0 {
			t.Errorf("%s : %d ligne(s), la migration n'en écrit aucune", table, n)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM api_tokens WHERE environments_limited <> 0 OR services_limited <> 0`); n != 0 {
		t.Error("une portée par environnement a été posée par la migration")
	}
}

// R-GESTE-5 (part de la table) : api_token_environments ne dit que le jeton et
// l'environnement ; aucune colonne ne lève une borne (dépôt d'image, commande,
// fichier, unité) ; api_token_services de même.
func TestR_GESTE_5_TheReachTablesHaveNoColumnThatLiftsABound(t *testing.T) {
	db := openTestDB(t)
	for table, want := range map[string]string{
		"api_token_environments": "token_id,environment_id",
		"api_token_services":     "token_id,service_id",
	} {
		rows, err := db.sql.Query(`SELECT name FROM pragma_table_info(?) ORDER BY cid`, table)
		if err != nil {
			t.Fatal(err)
		}
		var columns []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			columns = append(columns, name)
		}
		rows.Close()
		if got := strings.Join(columns, ","); got != want {
			t.Errorf("%s : colonnes %q, %q attendues", table, got, want)
		}
	}
}
