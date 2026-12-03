package store

import (
	"context"
	"strings"
	"testing"
)

// T07-04 : la migration des adresses (D5 §5, « Tables »).

// migrateBeforeAddresses joue les migrations d'avant celle des adresses, pose
// un annuaire où chaque cas de la migration a un service, puis joue la
// migration (SQL et étape Go).
//
//	svc_wiki    https://wiki.example.org         -> une adresse checked, chemin /
//	svc_plain   http://plain.example.org:8080    -> hôte seul : le port d'une URL n'est pas le port interne
//	svc_empty   (vide)                          -> aucune adresse
//	svc_old     https://shared.example.org       -> la plus ancienne déclaration : prend l'adresse
//	svc_new     https://shared.example.org       -> doublon : pas d'adresse, garde sa public_url
func migrateBeforeAddresses(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	var migration string
	for _, name := range names {
		switch version := migrationVersion(name); {
		case version < addressesMigration:
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		case version == addressesMigration:
			migration = name
		}
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1), ('m2', 'vps-2', 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, public_url, created_at, updated_at) VALUES
		('svc_wiki',  'm1', 'wiki',  'application', 'container', 'operator', 'https://wiki.example.org', 10, 10),
		('svc_plain', 'm1', 'plain', 'application', 'container', 'operator', 'http://plain.example.org:8080', 10, 10),
		('svc_empty', 'm1', 'empty', 'application', 'container', 'operator', '', 10, 10),
		('svc_old',   'm1', 'old',   'application', 'container', 'operator', 'https://shared.example.org', 5, 5),
		('svc_new',   'm2', 'new',   'application', 'container', 'operator', 'https://shared.example.org', 9, 9)`)
	if migration == "" {
		t.Fatalf("aucune migration %03d_*.sql (service_addresses, address_verdicts)", addressesMigration)
	}
	if err := db.apply(ctx, migration, addressesMigration); err != nil {
		t.Fatal(err)
	}
	return db
}

func addressOf(t *testing.T, db *DB, serviceID string) string {
	t.Helper()
	return text(t, db, `SELECT COALESCE((SELECT host || '|' || path || '|' || kind FROM service_addresses WHERE service_id = ?), '')`, serviceID)
}

// Départ : public_url libre. Arrivée : une adresse checked par public_url non
// vide (D5 §5, « Tables »).
func TestMigrationAddresses_EveryPublicURLBecomesACheckedAddress(t *testing.T) {
	db := migrateBeforeAddresses(t)
	cases := map[string]string{
		"svc_wiki":  "wiki.example.org|/|checked",
		"svc_plain": "plain.example.org|/|checked",
		"svc_empty": "",
	}
	for service, want := range cases {
		if got := addressOf(t, db, service); got != want {
			t.Errorf("%s: adresse %q, attendu %q", service, got, want)
		}
	}
	// Rien n'est routé : la migration n'écrit rien sur une machine.
	if got := count(t, db, `SELECT COUNT(*) FROM service_addresses WHERE kind != 'checked'`); got != 0 {
		t.Errorf("%d adresses migrées qui ne sont pas checked", got)
	}
}

// Un doublon de public_url : la plus ancienne déclaration prend l'adresse,
// l'autre n'en a pas et garde sa public_url.
func TestMigrationAddresses_OnDuplicateTheOldestDeclarationTakesTheAddress(t *testing.T) {
	db := migrateBeforeAddresses(t)
	if got := addressOf(t, db, "svc_old"); got != "shared.example.org|/|checked" {
		t.Errorf("la plus ancienne : %q", got)
	}
	if got := addressOf(t, db, "svc_new"); got != "" {
		t.Errorf("le doublon a reçu une adresse : %q", got)
	}
	if got := text(t, db, `SELECT public_url FROM declared_services WHERE id = 'svc_new'`); got != "https://shared.example.org" {
		t.Errorf("le doublon a perdu sa public_url : %q", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_addresses WHERE host = 'shared.example.org'`); got != 1 {
		t.Errorf("%d adresses pour shared.example.org, une attendue (R-D5-2)", got)
	}
}

// Le doublon est signalé « à traiter » (R-G1-11) : un fait dérivé, pas une
// table. Le service sans adresse pour sa public_url est listé, celui qui l'a
// prise ne l'est pas, ni celui dont la public_url est vide.
func TestMigrationAddresses_TheDuplicateIsSignaledToTheOperator(t *testing.T) {
	db := migrateBeforeAddresses(t)

	unmigrated, err := db.ListUnmigratedAddresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(unmigrated) != 1 || unmigrated[0].ServiceID != "svc_new" || unmigrated[0].ServiceName != "new" {
		t.Fatalf("à traiter : %+v, le seul svc_new attendu", unmigrated)
	}
	applied := count(t, db, `SELECT applied_at FROM schema_migrations WHERE version = 65`)
	if unmigrated[0].Since.Unix() != int64(applied) {
		t.Errorf("depuis %v, applied_at de la migration (%d) attendu", unmigrated[0].Since, applied)
	}

	// Le service reçoit une adresse qui reprend sa public_url : la ligne s'éteint.
	exec(t, db, `DELETE FROM service_addresses WHERE service_id = 'svc_old'`)
	exec(t, db, `INSERT INTO service_addresses (id, service_id, host, kind, created_at) VALUES ('adr_x', 'svc_new', 'shared.example.org', 'checked', 1)`)
	unmigrated, err = db.ListUnmigratedAddresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(unmigrated) != 1 || unmigrated[0].ServiceID != "svc_old" {
		t.Errorf("à traiter : %+v, svc_old (sans adresse maintenant) seul attendu", unmigrated)
	}
}

// insertAddress est le seul endroit qui connaît les colonnes obligatoires de
// service_addresses dans ces tests : si la migration en impose d'autres,
// c'est ici qu'on les ajoute.
func insertAddress(t *testing.T, db *DB, id, serviceID, host, path, kind string) error {
	t.Helper()
	if path == "" {
		_, err := db.sql.Exec(`INSERT INTO service_addresses (id, service_id, host, unit_name, port, kind, created_at) VALUES (?, ?, ?, '', 0, ?, 1)`,
			id, serviceID, host, kind)
		return err
	}
	_, err := db.sql.Exec(`INSERT INTO service_addresses (id, service_id, host, path, unit_name, port, kind, created_at) VALUES (?, ?, ?, ?, '', 0, ?, 1)`,
		id, serviceID, host, path, kind)
	return err
}

func openWithTwoServices(t *testing.T) *DB {
	t.Helper()
	db := migrateBeforeAddresses(t)
	exec(t, db, `DELETE FROM service_addresses`)
	return db
}

// R-D5-2 : le couple (hôte, chemin) est unique sur toute l'installation,
// quel que soit le service ; le chemin vaut « / » par défaut.
func TestR_D5_2_AnAddressIsAHostAndAPathUniqueOnTheWholeInstallation(t *testing.T) {
	db := openWithTwoServices(t)

	if err := insertAddress(t, db, "adr_1", "svc_wiki", "app.example.org", "", "checked"); err != nil {
		t.Fatalf("première adresse : %v", err)
	}
	if got := text(t, db, `SELECT path FROM service_addresses WHERE id = 'adr_1'`); got != "/" {
		t.Errorf("chemin par défaut %q, attendu /", got)
	}

	// Même hôte, même chemin : refusé, pour le même service comme pour un autre.
	for _, service := range []string{"svc_wiki", "svc_plain"} {
		err := insertAddress(t, db, "adr_dup_"+service, service, "app.example.org", "/", "checked")
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
			t.Errorf("même hôte et même chemin pour %s : %v, une contrainte d'unicité attendue", service, err)
		}
	}

	// Le chemin omis et le chemin « / » sont le même chemin.
	if err := insertAddress(t, db, "adr_dup_default", "svc_plain", "app.example.org", "", "checked"); err == nil {
		t.Error("deux adresses sans chemin pour le même hôte")
	}

	// Un autre chemin ou un autre hôte passent.
	if err := insertAddress(t, db, "adr_2", "svc_wiki", "app.example.org", "/admin", "checked"); err != nil {
		t.Errorf("même hôte, autre chemin : %v", err)
	}
	if err := insertAddress(t, db, "adr_3", "svc_plain", "autre.example.org", "/", "checked"); err != nil {
		t.Errorf("autre hôte, même chemin : %v", err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_addresses`); got != 3 {
		t.Errorf("%d adresses, trois attendues", got)
	}
}

// kind est routed ou checked, et rien d'autre : « mode » est réservé (05).
func TestR_D5_2_AnAddressKindIsRoutedOrChecked(t *testing.T) {
	db := openWithTwoServices(t)
	for _, kind := range []string{"routed", "checked"} {
		if err := insertAddress(t, db, "adr_"+kind, "svc_wiki", kind+".example.org", "/", kind); err != nil {
			t.Errorf("kind %s refusé : %v", kind, err)
		}
	}
	for _, kind := range []string{"", "managed", "observed", "Checked"} {
		if err := insertAddress(t, db, "adr_bad", "svc_wiki", "bad.example.org", "/", kind); err == nil {
			t.Errorf("kind %q accepté", kind)
		}
	}
}

// address_verdicts garde le dernier relevé seul : une ligne par adresse.
func TestAddressVerdicts_OnlyTheLastReadingIsKept(t *testing.T) {
	db := openWithTwoServices(t)
	if err := insertAddress(t, db, "adr_1", "svc_wiki", "app.example.org", "/", "checked"); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO address_verdicts (address_id, checked_at) VALUES ('adr_1', 1)`
	exec(t, db, insert)
	if _, err := db.sql.Exec(insert); err == nil {
		t.Error("deux relevés pour la même adresse : address_id doit être la clé primaire")
	}
	// Retirer l'adresse emporte son relevé.
	exec(t, db, `PRAGMA foreign_keys = ON`)
	exec(t, db, `DELETE FROM service_addresses WHERE id = 'adr_1'`)
	if got := count(t, db, `SELECT COUNT(*) FROM address_verdicts`); got != 0 {
		t.Errorf("%d relevés d'une adresse retirée", got)
	}
}

// Une public_url que AddressOfURL ne lit pas (hôte non ASCII) n'a pas pu
// prendre d'adresse : le service est listé « à traiter », pas sauté.
func TestMigrationAddresses_AnUnreadablePublicURLIsListed(t *testing.T) {
	db := migrateBeforeAddresses(t)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, public_url, created_at, updated_at)
		VALUES ('svc_utf8', 'm1', 'utf8', 'application', 'container', 'operator', 'https://été.example.org/', 11, 11)`)
	unmigrated, err := db.ListUnmigratedAddresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range unmigrated {
		if service.ServiceID == "svc_utf8" {
			return
		}
	}
	t.Errorf("à traiter : %+v, svc_utf8 attendu", unmigrated)
}
