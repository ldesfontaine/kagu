package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/migrations"
)

// address_hosts(host PK, service_id) tient « un hôte, un service » (R-D5-16) ;
// UNIQUE(host, path) de service_addresses ne le dit pas. La migration est
// celle dont le SQL nomme address_hosts : le test ne dépend d'aucun numéro.

const reservedHostsMigrationMarker = "address_hosts"

// migrateAddressHosts joue les migrations jusqu'à celle d'address_hosts
// exclue, pose le cas, puis joue celle-ci (SQL et étape Go).
//
//	svc_old   2026-01  wiki.example.org /          -> prend wiki.example.org
//	svc_new   2026-03  wiki.example.org /admin     -> hôte déjà pris : pas d'hôte
//	svc_case  2026-02  Shop.Example.ORG /          -> prend shop.example.org (forme canonique)
//	svc_dot   2026-04  shop.example.org. /blog     -> même hôte que le précédent : pas d'hôte
//	svc_utf   2026-02  XN--T-9FAB.example.org /    -> prend xn--t-9fab.example.org
//	svc_puny  2026-05  xn--t-9fab.example.org. /x  -> même hôte que le précédent : pas d'hôte
//	svc_two   2026-02  blog.example.org /, /api    -> un seul hôte pour deux adresses
//	svc_trail 2026-06  trail.example.org. /       -> prend trail.example.org, l'adresse est réécrite sans point
//	svc_dup   2026-07  dup.example.org., dup.example.org (même chemin) -> un seul hôte, une seule adresse
//	svc_none  2026-02  (aucune adresse)           -> aucun hôte
func migrateAddressHosts(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	var hostsMigration string
	for _, name := range names {
		content, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), reservedHostsMigrationMarker) {
			hostsMigration = name
			break
		}
		if err := db.apply(ctx, name, migrationVersion(name)); err != nil {
			t.Fatal(err)
		}
	}
	if hostsMigration == "" {
		t.Fatal("aucune migration ne crée address_hosts")
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	for _, service := range []struct {
		id  string
		age int
	}{{"svc_old", 100}, {"svc_case", 200}, {"svc_utf", 200}, {"svc_two", 200}, {"svc_none", 200}, {"svc_new", 300}, {"svc_dot", 400}, {"svc_puny", 500}, {"svc_trail", 600}, {"svc_dup", 700}} {
		exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, public_url, created_at, updated_at)
			VALUES (?, 'm1', ?, 'application', 'container', 'operator', '', ?, ?)`, service.id, service.id, service.age, service.age)
	}
	seedServiceAddress(t, db, "a1", "svc_old", "wiki.example.org", "/")
	seedServiceAddress(t, db, "a2", "svc_new", "wiki.example.org", "/admin")
	seedServiceAddress(t, db, "a3", "svc_case", "Shop.Example.ORG", "/")
	seedServiceAddress(t, db, "a4", "svc_dot", "shop.example.org.", "/blog")
	seedServiceAddress(t, db, "a5", "svc_utf", "XN--T-9FAB.example.org", "/")
	seedServiceAddress(t, db, "a6", "svc_puny", "xn--t-9fab.example.org.", "/x")
	seedServiceAddress(t, db, "a7", "svc_two", "blog.example.org", "/")
	seedServiceAddress(t, db, "a8", "svc_two", "blog.example.org", "/api")
	seedServiceAddress(t, db, "a9", "svc_trail", "trail.example.org.", "/")
	seedServiceAddress(t, db, "a10", "svc_dup", "dup.example.org.", "/")
	seedServiceAddress(t, db, "a11", "svc_dup", "dup.example.org", "/")
	exec(t, db, `UPDATE declared_services SET public_url = 'https://trail.example.org./' WHERE id = 'svc_trail'`)
	// Février 2026 : un hôte non ASCII, écrit tel quel par la 065 depuis la public_url.
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, nature, origin, declared_by, public_url, created_at, updated_at)
		VALUES ('svc_utf8', 'm1', 'svc_utf8', 'application', 'container', 'operator', 'https://été.example.org/', 1770000000, 1770000000)`)
	seedServiceAddress(t, db, "a12", "svc_utf8", "été.example.org", "/")
	if err := db.apply(ctx, hostsMigration, migrationVersion(hostsMigration)); err != nil {
		t.Fatal(err)
	}
	return db
}

func seedServiceAddress(t *testing.T, db *DB, id, serviceID, host, path string) {
	t.Helper()
	exec(t, db, `INSERT INTO service_addresses (id, service_id, host, path, kind, created_at) VALUES (?, ?, ?, ?, 'checked', 1)`,
		id, serviceID, host, path)
}

func holderOf(t *testing.T, db *DB, host string) string {
	t.Helper()
	return text(t, db, `SELECT COALESCE((SELECT service_id FROM address_hosts WHERE host = ?), '')`, host)
}

func TestMigrationAddressHosts_TheOldestServiceTakesTheHost(t *testing.T) {
	db := migrateAddressHosts(t)
	want := map[string]string{
		"wiki.example.org":       "svc_old",
		"shop.example.org":       "svc_case",
		"xn--t-9fab.example.org": "svc_utf",
		"blog.example.org":       "svc_two",
		"trail.example.org":      "svc_trail",
		"dup.example.org":        "svc_dup",
	}
	for host, service := range want {
		if got := holderOf(t, db, host); got != service {
			t.Errorf("%s : tenu par %q, %q attendu", host, got, service)
		}
	}
	if got := count(t, db, `SELECT COUNT(*) FROM address_hosts`); got != len(want) {
		t.Errorf("%d hôtes, %d attendus (un par nom, dans sa forme canonique)", got, len(want))
	}
}

// Aucun hôte n'entre sous une autre forme que la canonique : minuscules, sans
// point final, ASCII.
func TestMigrationAddressHosts_EveryHostIsCanonical(t *testing.T) {
	db := migrateAddressHosts(t)
	rows, err := db.sql.Query(`SELECT host FROM service_addresses`)
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := collect(rows, func(row scanner) (string, error) {
		var host string
		err := row.Scan(&host)
		return host, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) == 0 {
		t.Fatal("aucune adresse après la migration")
	}
	for _, host := range hosts {
		if host != shape.CanonicalHost(host) {
			t.Errorf("%q est dans service_addresses sous une forme non canonique", host)
		}
		if got := count(t, db, `SELECT COUNT(*) FROM address_hosts WHERE host = ?`, host); got != 1 {
			t.Errorf("%q est dans service_addresses mais pas dans address_hosts", host)
		}
	}
}

// Un hôte sans forme canonique ne tient rien : sa ligne s'en va comme celle du
// perdant d'un hôte, sa public_url reste, le service paraît « à traiter »
// (ARB-58).
func TestR_D5_16_AHostWithoutACanonicalFormHoldsNothing(t *testing.T) {
	db := migrateAddressHosts(t)
	if got := count(t, db, `SELECT COUNT(*) FROM service_addresses WHERE service_id = 'svc_utf8'`); got != 0 {
		t.Errorf("%d adresse(s) pour svc_utf8, aucune attendue", got)
	}
	if got := holderOf(t, db, "xn--t-9fab.example.org"); got != "svc_utf" {
		t.Errorf("xn--t-9fab.example.org tenu par %q, svc_utf attendu", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM address_hosts WHERE host = 'été.example.org'`); got != 0 {
		t.Errorf("été.example.org est dans address_hosts")
	}
	if got := text(t, db, `SELECT public_url FROM declared_services WHERE id = 'svc_utf8'`); got != "https://été.example.org/" {
		t.Errorf("public_url de svc_utf8 : %q", got)
	}
	unmigrated, err := db.ListUnmigratedAddresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range unmigrated {
		if service.ServiceID == "svc_utf8" {
			return
		}
	}
	t.Errorf("svc_utf8 n'est pas « à traiter » : %+v", unmigrated)
}

// Le service qui perd le nom ne garde pas d'adresse sur un hôte qu'un autre
// tient : sinon service_addresses dirait deux services sur un nom. Sa ligne,
// née de sa public_url (065), est retirée ; la public_url reste, et le service
// paraît « à traiter » (address_unmigrated).
func TestMigrationAddressHosts_NoServiceKeepsAnAddressOnAHostAnotherOneHolds(t *testing.T) {
	db := migrateAddressHosts(t)
	got := count(t, db, `
		SELECT COUNT(*) FROM service_addresses a
		JOIN address_hosts h ON h.service_id <> a.service_id
		WHERE lower(rtrim(a.host, '.')) = h.host`)
	if got != 0 {
		t.Errorf("%d adresse(s) sur un nom tenu par un autre service", got)
	}
	for _, id := range []string{"a1", "a3", "a5", "a7", "a8"} {
		if count(t, db, `SELECT COUNT(*) FROM service_addresses WHERE id = ?`, id) != 1 {
			t.Errorf("l'adresse %s du service qui tient son nom a disparu", id)
		}
	}
}

func TestMigrationAddressHosts_AHostIsOneRowAndGoesWithItsService(t *testing.T) {
	db := migrateAddressHosts(t)
	if _, err := db.sql.Exec(`INSERT INTO address_hosts (host, service_id) VALUES ('wiki.example.org', 'svc_new')`); err == nil {
		t.Error("deux lignes pour le même hôte : host est la clé primaire")
	}
	if _, err := db.sql.Exec(`INSERT INTO address_hosts (host, service_id) VALUES ('neuf.example.org', 'svc_absent')`); err == nil {
		t.Error("un hôte pour un service qui n'existe pas : service_id référence declared_services")
	}
	if got := count(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'address_hosts' AND sql LIKE '%service_id%'`); got == 0 {
		t.Error("pas d'index sur service_id (04-modele-donnees.md : index service_id)")
	}
	exec(t, db, `PRAGMA foreign_keys = ON`)
	exec(t, db, `DELETE FROM declared_services WHERE id = 'svc_old'`)
	if got := holderOf(t, db, "wiki.example.org"); got != "" {
		t.Errorf("le service supprimé tient encore wiki.example.org (%q) : ON DELETE CASCADE attendu", got)
	}
}

// L'adresse gardée est réécrite sous la forme canonique de son hôte : DeleteAddress
// libère l'hôte par la valeur stockée, et un point final laissé par la 065 le
// tiendrait pour toujours.
func TestMigrationAddressHosts_AKeptAddressIsRewrittenAndItsHostFreedWithIt(t *testing.T) {
	db := migrateAddressHosts(t)
	if got := text(t, db, `SELECT host FROM service_addresses WHERE id = 'a9'`); got != "trail.example.org" {
		t.Fatalf("hôte de l'adresse migrée : %q, trail.example.org attendu", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_addresses WHERE service_id = 'svc_dup'`); got != 1 {
		t.Errorf("%d adresse(s) pour svc_dup, une seule attendue (le doublon que la réécriture ferait naître est retiré)", got)
	}
	// Le code d'aujourd'hui lit les colonnes des migrations suivantes.
	versions, err := db.AppliedVersions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	applyMigrationsAfter(t, db, slices.Max(versions))
	addresses, err := db.ListAddresses(context.Background(), "svc_trail")
	if err != nil || len(addresses) != 1 {
		t.Fatalf("adresses de svc_trail : %v %v", addresses, err)
	}
	if err := db.DeleteAddress(context.Background(), addresses[0]); err != nil {
		t.Fatal(err)
	}
	if got := holderOf(t, db, "trail.example.org"); got != "" {
		t.Errorf("l'hôte reste tenu par %q après le retrait de sa dernière adresse", got)
	}
}

// Un service migré, dont la public_url porte un point final, n'est pas « à
// reprendre » : son adresse existe sous la forme canonique.
func TestMigrationAddressHosts_AMigratedServiceIsNotListedAsUnmigrated(t *testing.T) {
	db := migrateAddressHosts(t)
	unmigrated, err := db.ListUnmigratedAddresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range unmigrated {
		if service.ServiceID == "svc_trail" {
			t.Errorf("svc_trail est dit « à reprendre » alors que son adresse existe : %+v", service)
		}
	}
}
