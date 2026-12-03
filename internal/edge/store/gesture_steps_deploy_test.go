package store

import (
	"strings"
	"testing"
)

// R-GESTE-4, B-1 (T06-17) : les étapes d'un déploiement vivent dans
// gesture_steps, sous run:<id>, et nulle part ailleurs. Aucune autre table
// d'étapes, et ni le run ni la version (service_releases, T06-16) ne portent
// une colonne d'étapes : une seconde table d'étapes est le piège du ticket.
// (totp_last_step, le pas de 30 s du code, n'est pas une étape : seules les
// tables du déploiement sont lues colonne par colonne.)
func TestR_GESTE_4_OnlyGestureStepsKeepsTheSteps(t *testing.T) {
	db := openTestDB(t)
	rows, err := db.sql.Query(`
		SELECT m.name, p.name FROM sqlite_master AS m, pragma_table_info(m.name) AS p
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		seen++
		if table == "gesture_steps" {
			continue
		}
		isDeployTable := table == "action_runs" || table == "service_releases"
		if strings.Contains(table, "step") || isDeployTable && strings.Contains(column, "step") {
			t.Errorf("%s.%s : les étapes d'un geste ne vivent que dans gesture_steps", table, column)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Fatal("no column seen: the guard no longer sees the schema")
	}
}

// Les étapes d'un run s'écrivent et se relisent sous run:<id> : le sujet
// que le ticket nomme, et celui que la purge des runs efface.
func TestR_GESTE_4_ARunSubjectIsRunColonItsID(t *testing.T) {
	if got := runSubject("8f3a"); got != "run:8f3a" {
		t.Fatalf("run subject %q", got)
	}
}
