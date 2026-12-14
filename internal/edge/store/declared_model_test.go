package store

import (
	"context"
	"testing"
)

// declared_services gagne model_name, model_version,
// model_digest (D6 §5, « étape 8 »). Le service installé ne diffère d'un
// service écrit à la main que par ces trois colonnes (R-D6-2) : toutes vides,
// ou toutes posées.

var modelColumns = []string{"model_name", "model_version", "model_digest"}

func TestR_D6_2_DeclaredServicesCarryTheModelTheyCameFrom(t *testing.T) {
	db := environmentsBench(t)
	for _, column := range modelColumns {
		if got := count(t, db, `SELECT COUNT(*) FROM pragma_table_info('declared_services') WHERE name = ?`, column); got != 1 {
			t.Fatalf("declared_services has no column %s", column)
		}
	}
	// Une seule maison : ni les unités ni les projets ne les portent.
	for _, table := range []string{"service_units", "projects", "environments"} {
		if got := count(t, db, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name LIKE 'model\_%' ESCAPE '\'`, table); got != 0 {
			t.Errorf("%s carries %d model columns", table, got)
		}
	}
}

// Un service écrit à la main n'a pas de modèle : les trois colonnes sont
// vides (jamais NULL : l'écran lit une chaîne), pour les lignes d'avant comme
// pour les nouvelles.
func TestR_D6_2_AServiceWrittenByHandHasNoModel(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_hand", "m1", "env_acme")); err != nil {
		t.Fatal(err)
	}
	for _, column := range modelColumns {
		if got := text(t, db, `SELECT CAST(`+column+` AS TEXT) FROM declared_services WHERE id = 'svc_hand'`); got != "" && got != "0" {
			t.Errorf("%s = %q, want empty", column, got)
		}
		if got := count(t, db, `SELECT COUNT(*) FROM declared_services WHERE `+column+` IS NULL`); got != 0 {
			t.Errorf("%s is NULL on %d rows", column, got)
		}
	}
}

// Le nom, la version et l'empreinte vont ensemble : « vient de nom@version »
// avec l'empreinte vue à l'installation (D6 §6 : « le modèle a changé »). Une
// ligne qui n'en a qu'une est refusée par la base.
func TestR_D6_2_TheThreeModelColumnsAreAllSetOrAllEmpty(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	if err := db.InsertDeclaredService(ctx, wordpressOn("svc_hand", "m1", "env_acme")); err != nil {
		t.Fatal(err)
	}
	for label, statement := range map[string]string{
		"name alone":      `UPDATE declared_services SET model_name = 'wordpress' WHERE id = 'svc_hand'`,
		"version alone":   `UPDATE declared_services SET model_version = 2 WHERE id = 'svc_hand'`,
		"digest alone":    `UPDATE declared_services SET model_digest = 'sha256:aa' WHERE id = 'svc_hand'`,
		"name and digest": `UPDATE declared_services SET model_name = 'wordpress', model_digest = 'sha256:aa' WHERE id = 'svc_hand'`,
	} {
		if _, err := db.sql.ExecContext(ctx, statement); err == nil {
			t.Errorf("%s: the base accepted it", label)
		}
	}
	exec(t, db, `UPDATE declared_services SET model_name = 'wordpress', model_version = 2, model_digest = 'sha256:aa' WHERE id = 'svc_hand'`)
	exec(t, db, `UPDATE declared_services SET model_name = '', model_version = 0, model_digest = '' WHERE id = 'svc_hand'`)
}
