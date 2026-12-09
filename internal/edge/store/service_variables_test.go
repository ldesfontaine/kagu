package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Les colonnes de service_variables, telles que D3 §5 et 04-modele-donnees
// les donnent : un nom et ce qu'on sait de lui, jamais sa valeur.
var serviceVariableColumns = []string{
	"service_id", "name", "declared", "required", "birth", "generator", "length",
	"aliases", "source", "help", "present", "seen_at",
}

// seedVariableService pose une machine et un service, sans passer par
// l'annuaire : le test parle du schéma.
func seedVariableService(t *testing.T, db *DB, serviceID string) {
	t.Helper()
	exec(t, db, `INSERT OR IGNORE INTO machines (id, name, created_at) VALUES (?, 'vps-1', 1)`, m1)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, created_at, updated_at)
		VALUES (?, ?, ?, '', 'application', 'compose', ?, 'operator', 1, 1)`, serviceID, m1, serviceID, serviceID)
}

// declareVariable pose une variable déclarée, saisie, obligatoire.
func declareVariable(t *testing.T, db *DB, serviceID, name string) {
	t.Helper()
	exec(t, db, `INSERT INTO service_variables (service_id, name, declared, required, birth, generator, length, aliases, source, help)
		VALUES (?, ?, 1, 1, 'typed', '', 0, '[]', 'operator', 'Le mot de passe de la boîte d''envoi.')`, serviceID, name)
}

// recordSeenNames écrit ce que le rapport de déploiement d'un service a vu :
// les noms de son .env, tels que l'agent les rend (T06-17), dans une
// transaction comme celle d'ApplyRunResult.
func recordSeenNames(t *testing.T, db *DB, serviceID string, names []string, at time.Time) {
	t.Helper()
	ctx := context.Background()
	err := db.inTx(ctx, "record seen names", func(tx *sql.Tx) error {
		return recordSeenVariables(ctx, tx, serviceID, names, at)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// tablesHolding rend « table.colonne » de chaque cellule de la base qui
// contient witness, tel qu'un « sqlite3 .dump » le montrerait.
func tablesHolding(t *testing.T, db *DB, witness string) []string {
	t.Helper()
	tables := schemaTables(t, db)
	var found []string
	for _, table := range tables {
		cells, err := db.sql.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := cells.Columns()
		for cells.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for index := range values {
				pointers[index] = &values[index]
			}
			if err := cells.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			for index, value := range values {
				cell := fmt.Sprint(value)
				if raw, ok := value.([]byte); ok {
					cell = string(raw)
				}
				if strings.Contains(cell, witness) {
					found = append(found, table+"."+columns[index])
				}
			}
		}
		cells.Close()
	}
	return found
}

// R-D3-1, R-SEC-1 : le serveur garde le nom d'une variable secrète, si elle
// est obligatoire, comment elle naît, ses alias ; aucune colonne ne peut
// garder une valeur. Le schéma relu n'a que les colonnes de D3 §5, et un
// rapport qui porterait une valeur (un nom « NOM=valeur ») n'en laisse rien
// dans la base.
func TestR_D3_1_NoColumnCanHoldAValue(t *testing.T) {
	db := openTestDB(t)
	columns := tableColumns(t, db, "service_variables")
	if len(columns) == 0 {
		t.Fatal("no service_variables table")
	}
	if !slices.Equal(columns, serviceVariableColumns) {
		t.Fatalf("service_variables columns %v, want exactly %v: a column more could keep a value", columns, serviceVariableColumns)
	}
	for _, column := range columns {
		for _, word := range []string{"value", "secret", "content", "cipher", "sealed"} {
			if strings.Contains(column, word) {
				t.Errorf("column %q", column)
			}
		}
	}

	const witness = "temoin-valeur-0624"
	seedVariableService(t, db, "svc_mail")
	declareVariable(t, db, "svc_mail", "SMTP_PASSWORD")
	recordSeenNames(t, db, "svc_mail", []string{
		"SMTP_PASSWORD=" + witness, "TOKEN", witness, "A " + witness, "B\n" + witness,
	}, time.Unix(1_700_000_000, 0))
	if holding := tablesHolding(t, db, witness); len(holding) != 0 {
		t.Fatalf("the witness is kept in %v", holding)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables WHERE service_id = 'svc_mail' AND name LIKE '%=%'`); got != 0 {
		t.Fatalf("%d names carry a value", got)
	}
}

// Le schéma tient lui-même les formes de D3 §5 : un nom au motif de env, une
// naissance, un générateur et une source connus, une longueur de 16 à 128
// pour une variable tirée, 4 alias au plus, la présence 0, 1 ou NULL. Une
// écriture qui contournerait le composant ne passe pas.
func TestServiceVariables_TheSchemaHoldsItsShapes(t *testing.T) {
	db := openTestDB(t)
	if len(tableColumns(t, db, "service_variables")) == 0 {
		t.Fatal("no service_variables table")
	}
	seedVariableService(t, db, "svc_a")
	insert := func(name, birth, generator string, length int, aliases, source string, present any) error {
		_, err := db.sql.Exec(`INSERT INTO service_variables (service_id, name, declared, required, birth, generator, length, aliases, source, help, present)
			VALUES ('svc_a', ?, 1, 1, ?, ?, ?, ?, ?, '', ?)`, name, birth, generator, length, aliases, source, present)
		return err
	}
	accepted := []struct {
		name                       string
		variable, birth, generator string
		length                     int
		aliases, source            string
		present                    any
	}{
		{"saisie", "SMTP_PASSWORD", "typed", "", 0, "[]", "operator", nil},
		{"minuscules", "database__connection__password", "typed", "", 0, "[]", "model", 1},
		{"tirée", "DB_PASSWORD", "generated", "password", 32, `["POSTGRES_PASSWORD"]`, "model", 0},
		{"bornes", "_K", "generated", "hex", 16, `["A","B","C","D"]`, "operator", nil},
		{"128", "K128", "generated", "base64url", 128, "[]", "operator", nil},
		{"64 caractères", "A" + strings.Repeat("b", 63), "typed", "", 0, "[]", "operator", nil},
	}
	for _, c := range accepted {
		if err := insert(c.variable, c.birth, c.generator, c.length, c.aliases, c.source, c.present); err != nil {
			t.Errorf("%s refused: %v", c.name, err)
		}
	}
	refused := []struct {
		name                       string
		variable, birth, generator string
		length                     int
		aliases, source            string
		present                    any
	}{
		{"nom vide", "", "typed", "", 0, "[]", "operator", nil},
		{"chiffre en tête", "1A", "typed", "", 0, "[]", "operator", nil},
		{"tiret", "A-B", "typed", "", 0, "[]", "operator", nil},
		{"une valeur dans le nom", "A=s3cret", "typed", "", 0, "[]", "operator", nil},
		{"espace", "A B", "typed", "", 0, "[]", "operator", nil},
		{"65 caractères", "A" + strings.Repeat("b", 64), "typed", "", 0, "[]", "operator", nil},
		{"naissance inconnue", "N1", "random", "", 0, "[]", "operator", nil},
		{"tirée sans générateur", "N2", "generated", "", 32, "[]", "operator", nil},
		{"générateur inconnu", "N3", "generated", "uuid", 32, "[]", "operator", nil},
		{"tirée de 15", "N4", "generated", "hex", 15, "[]", "operator", nil},
		{"tirée de 129", "N5", "generated", "hex", 129, "[]", "operator", nil},
		{"alias hors JSON", "N6", "generated", "hex", 32, "POSTGRES_PASSWORD", "operator", nil},
		{"5 alias", "N7", "generated", "hex", 32, `["A","B","C","D","E"]`, "operator", nil},
		{"source inconnue", "N8", "typed", "", 0, "[]", "agent", nil},
		{"présence 2", "N9", "typed", "", 0, "[]", "operator", 2},
	}
	for _, c := range refused {
		if err := insert(c.variable, c.birth, c.generator, c.length, c.aliases, c.source, c.present); err == nil {
			t.Errorf("%s accepted", c.name)
		}
	}
	if err := insert("SMTP_PASSWORD", "typed", "", 0, "[]", "operator", nil); err == nil {
		t.Error("the same name twice in a service accepted")
	}
}

// D3 §5, R-VIE-6 : les variables partent avec leur service.
func TestServiceVariables_LeaveWithTheirService(t *testing.T) {
	db := openTestDB(t)
	seedVariableService(t, db, "svc_a")
	seedVariableService(t, db, "svc_b")
	declareVariable(t, db, "svc_a", "SMTP_PASSWORD")
	declareVariable(t, db, "svc_b", "SMTP_PASSWORD")
	exec(t, db, `DELETE FROM declared_services WHERE id = 'svc_a'`)
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables`); got != 1 {
		t.Fatalf("%d variables left, want only svc_b's", got)
	}
}

// D3 §5 : au rapport, present et seen_at se mettent à jour ; un nom vu et
// non déclaré entre avec declared = 0. Ce qu'on a déclaré d'une variable
// (obligatoire, naissance, aide) ne bouge pas. Le serveur ne lit « posée »
// que là : il n'a jamais vu le .env.
func TestServiceVariables_AReportMarksWhatTheAgentSaw(t *testing.T) {
	db := openTestDB(t)
	seedVariableService(t, db, "svc_mail")
	seedVariableService(t, db, "svc_other")
	declareVariable(t, db, "svc_mail", "SMTP_PASSWORD")
	declareVariable(t, db, "svc_mail", "API_KEY")
	declareVariable(t, db, "svc_other", "API_KEY")
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables WHERE present IS NULL AND seen_at IS NULL`); got != 3 {
		t.Fatalf("%d variables unseen before any report, want 3", got)
	}

	at := time.Unix(1_700_000_000, 0)
	recordSeenNames(t, db, "svc_mail", []string{"SMTP_PASSWORD", "LEGACY_TOKEN"}, at)
	read := func(name string) string {
		return text(t, db, `SELECT declared || '/' || required || '/' || birth || '/' || COALESCE(present, 'null') || '/' || COALESCE(seen_at, 'null') || '/' || help
			FROM service_variables WHERE service_id = 'svc_mail' AND name = ?`, name)
	}
	seen := fmt.Sprint(at.Unix())
	if got := read("SMTP_PASSWORD"); got != "1/1/typed/1/"+seen+"/Le mot de passe de la boîte d'envoi." {
		t.Errorf("declared and seen: %s", got)
	}
	if got := read("API_KEY"); got != "1/1/typed/0/"+seen+"/Le mot de passe de la boîte d'envoi." {
		t.Errorf("declared and not seen: %s", got)
	}
	if got := read("LEGACY_TOKEN"); !strings.HasPrefix(got, "0/0/typed/1/"+seen+"/") {
		t.Errorf("seen and not declared: %s", got)
	}
	if got := text(t, db, `SELECT COALESCE(present, 'null') FROM service_variables WHERE service_id = 'svc_other'`); got != "null" {
		t.Errorf("another service's variable moved: present %s", got)
	}

	// Le rapport suivant ne voit plus LEGACY_TOKEN : il n'est plus « posé ».
	recordSeenNames(t, db, "svc_mail", []string{"SMTP_PASSWORD", "API_KEY"}, at.Add(time.Hour))
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables WHERE service_id = 'svc_mail' AND name = 'LEGACY_TOKEN' AND present = 1`); got != 0 {
		t.Error("a name the agent no longer sees is still present")
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables WHERE service_id = 'svc_mail' AND declared = 1 AND present = 1`); got != 2 {
		t.Errorf("%d declared variables present after the second report, want 2", got)
	}
}

// D3 §5 : 64 variables par service ; le rapport porte jusqu'à 128 noms
// (T06-17). Les déclarées restent toujours ; les noms vus en trop ne
// s'ajoutent pas au-delà de la borne.
func TestServiceVariables_AReportNeverGoesBeyondTheBound(t *testing.T) {
	db := openTestDB(t)
	seedVariableService(t, db, "svc_big")
	declareVariable(t, db, "svc_big", "ZZ_DECLARED_1")
	declareVariable(t, db, "svc_big", "ZZ_DECLARED_2")
	names := []string{"ZZ_DECLARED_1", "ZZ_DECLARED_2"}
	for index := range 126 {
		names = append(names, fmt.Sprintf("SEEN_%03d", index))
	}
	recordSeenNames(t, db, "svc_big", names, time.Unix(1_700_000_000, 0))
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables WHERE service_id = 'svc_big'`); got > 64 {
		t.Fatalf("%d variables kept for one service, at most 64", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_variables WHERE service_id = 'svc_big' AND declared = 1 AND present = 1`); got != 2 {
		t.Fatalf("%d declared variables seen, want both kept", got)
	}
}
