package store

import (
	"strings"
	"testing"
)

// T07-06 : les deux colonnes de la table machines (D5 R-D5-22, R-D5-23). Le
// test passe par le SQL : la base est le seul juge de l'unicité, comme pour
// (hôte, chemin) d'une adresse (R-D5-2).

func insertBareMachine(t *testing.T, db *DB, id, name string) {
	t.Helper()
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES (?, ?, 1)`, id, name)
}

// Départ : ni domaine de base ni nom public (001_schema.sql:20-28). Arrivée :
// deux colonnes de texte, vides par défaut : une machine d'avant n'en a pas.
func TestR_D5_6_TheTwoColumnsAreEmptyByDefault(t *testing.T) {
	db := openTestDB(t)
	insertBareMachine(t, db, "m1", "vps-1")
	if got := text(t, db, `SELECT base_domain || '|' || public_name FROM machines WHERE id = 'm1'`); got != "|" {
		t.Errorf("base_domain|public_name d'une machine neuve : %q, attendu vide", got)
	}
	if got := text(t, db, `SELECT type FROM pragma_table_info('machines') WHERE name = 'base_domain'`); got != "TEXT" {
		t.Errorf("type de base_domain : %q", got)
	}
}

// R-D5-23 : l'index unique ne porte que sur une valeur non vide ; toutes les
// machines sans domaine de base se partagent le vide.
func TestR_D5_23_TheBaseDomainIsUniqueWhenItIsNotEmpty(t *testing.T) {
	db := openTestDB(t)
	insertBareMachine(t, db, "m1", "vps-1")
	insertBareMachine(t, db, "m2", "vps-2")
	insertBareMachine(t, db, "m3", "vps-3")

	// Deux machines sans domaine : le vide n'est pas un doublon.
	exec(t, db, `UPDATE machines SET base_domain = '' WHERE id IN ('m1', 'm2', 'm3')`)

	exec(t, db, `UPDATE machines SET base_domain = 'apps.example.org' WHERE id = 'm1'`)
	_, err := db.sql.Exec(`UPDATE machines SET base_domain = 'apps.example.org' WHERE id = 'm2'`)
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("le même domaine de base sur une seconde machine : %v, attendu une contrainte UNIQUE", err)
	}
	// Un autre domaine passe ; la machine qui le porte peut le redire.
	exec(t, db, `UPDATE machines SET base_domain = 'apps-eu.example.org' WHERE id = 'm2'`)
	exec(t, db, `UPDATE machines SET base_domain = 'apps.example.org' WHERE id = 'm1'`)

	// Le retirer le rend à qui le veut.
	exec(t, db, `UPDATE machines SET base_domain = '' WHERE id = 'm1'`)
	exec(t, db, `UPDATE machines SET base_domain = 'apps.example.org' WHERE id = 'm3'`)
}

// R-D5-22 : le nom public n'a pas d'index : deux machines derrière le même
// nom (un répartiteur posé par la personne) n'est pas à Kagu d'en juger.
// Point ouvert 5 de PREP-T07-06 : à confirmer par Lucas, ce test le tient tel
// quel.
func TestR_D5_22_ThePublicNameHasNoUniqueIndex(t *testing.T) {
	db := openTestDB(t)
	insertBareMachine(t, db, "m1", "vps-1")
	insertBareMachine(t, db, "m2", "vps-2")
	exec(t, db, `UPDATE machines SET public_name = 'vps-1.example.org' WHERE id = 'm1'`)
	exec(t, db, `UPDATE machines SET public_name = 'vps-1.example.org' WHERE id = 'm2'`)
}

// La migration n'efface rien : une machine d'avant garde son adresse, que
// serve a vue à l'ouverture du flux (RecordConnection, machines.go:298).
func TestR_D5_22_TheMachineAddressStaysWhatServeSaw(t *testing.T) {
	db := openTestDB(t)
	exec(t, db, `INSERT INTO machines (id, name, address, created_at) VALUES ('m1', 'vps-1', '203.0.113.7', 1)`)
	exec(t, db, `UPDATE machines SET public_name = 'vps-1.example.org', base_domain = 'apps.example.org' WHERE id = 'm1'`)
	if got := text(t, db, `SELECT address FROM machines WHERE id = 'm1'`); got != "203.0.113.7" {
		t.Errorf("l'adresse vue par serve a changé : %q", got)
	}
}
