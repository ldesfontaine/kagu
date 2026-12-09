package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// proxySubnetMigrationSuffix : le test trouve la migration de T07-08 par son
// sujet ; son numéro peut changer au train.
const proxySubnetMigrationSuffix = "_proxy_subnet.sql"

// migrateBeforeProxySubnet joue les migrations d'avant, pose deux services
// d'une machine, puis joue celle de la /28.
func migrateBeforeProxySubnet(t *testing.T) *DB {
	t.Helper()
	db, target, targetVersion := migrateUpTo(t, proxySubnetMigrationSuffix)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1), ('m2', 'vps-2', 1)`)
	for _, row := range [][2]string{{"svc_a", "m1"}, {"svc_b", "m1"}, {"svc_c", "m2"}} {
		exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, created_at, updated_at)
			VALUES ('`+row[0]+`', '`+row[1]+`', '`+row[0]+`', '', 'application', 'compose', '`+row[0]+`', 'operator', 1, 1)`)
	}
	if err := db.apply(context.Background(), target, targetVersion); err != nil {
		t.Fatalf("the migration fails on a base with services: %v", err)
	}
	// Les lectures du code d'aujourd'hui veulent les colonnes des migrations
	// suivantes.
	applyMigrationsAfter(t, db, targetVersion)
	return db
}

// Un service d'avant n'a pas de /28 ; une machine d'avant reçoit la plage par
// défaut (le défaut de la colonne), sans /28 tenue.
func TestMigrationProxySubnet_AMachineOfBeforeGetsTheDefault(t *testing.T) {
	db := migrateBeforeProxySubnet(t)
	if got := count(t, db, `SELECT count(*) FROM declared_services WHERE proxy_subnet = ''`); got != 3 {
		t.Errorf("%d services without a /28, want 3", got)
	}
	servicesRange, taken, err := db.MachineProxySubnets(context.Background(), "m1")
	if err != nil || servicesRange != deploy.DefaultServicesRange || len(taken) != 0 {
		t.Errorf("range %q, taken %v, %v", servicesRange, taken, err)
	}
}

// R-ADR-9 : une /28 n'appartient qu'à un service de sa machine ; elle se
// garde une fois et ne change plus ; une autre machine peut avoir la même.
func TestR_ADR_9_A28BelongsToOneServiceOfItsMachine(t *testing.T) {
	db := migrateBeforeProxySubnet(t)
	ctx := context.Background()
	if err := db.HoldDeclaredServiceProxySubnet(ctx, "svc_a", "172.29.0.0/28"); err != nil {
		t.Fatal(err)
	}
	if err := db.HoldDeclaredServiceProxySubnet(ctx, "svc_a", "172.29.0.0/28"); err != nil {
		t.Fatalf("holding the same /28 again: %v", err)
	}
	if err := db.HoldDeclaredServiceProxySubnet(ctx, "svc_b", "172.29.0.0/28"); !errors.Is(err, errProxySubnetMoved) {
		t.Fatalf("a /28 of another service of the machine: %v", err)
	}
	if err := db.HoldDeclaredServiceProxySubnet(ctx, "svc_a", "172.29.0.16/28"); !errors.Is(err, errProxySubnetMoved) {
		t.Fatalf("a held /28 changed: %v", err)
	}
	if err := db.HoldDeclaredServiceProxySubnet(ctx, "svc_c", "172.29.0.0/28"); err != nil {
		t.Fatalf("the same /28 on another machine: %v", err)
	}
	if err := db.HoldDeclaredServiceProxySubnet(ctx, "svc_missing", "172.29.0.32/28"); !errors.Is(err, directory.ErrNotFound) {
		t.Fatalf("a missing service: %v", err)
	}
	servicesRange, taken, err := db.MachineProxySubnets(ctx, "m1")
	if err != nil || servicesRange != deploy.DefaultServicesRange || !slices.Equal(taken, []string{"172.29.0.0/28"}) {
		t.Fatalf("range %q, taken %v, %v", servicesRange, taken, err)
	}
	if service, err := db.GetDeclaredService(ctx, "svc_a"); err != nil || service.ProxySubnet != "172.29.0.0/28" {
		t.Fatalf("read back %q, %v", service.ProxySubnet, err)
	}
}
