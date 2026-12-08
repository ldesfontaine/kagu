package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
)

// filesBench : une base migrée, une machine et deux services.
func filesBench(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO declared_services (id, name, machine_id, nature, origin, compose_project, declared_by, created_at, updated_at) VALUES
		('svc_a', 'nginx', 'm1', 'application', 'compose', 'nginx', 'operator', 1, 1),
		('svc_b', 'proxy', 'm1', 'infra', 'compose', 'proxy', 'operator', 1, 1)`)
	return db
}

func insertContent(db *DB, content string) (string, error) {
	digest := testkit.SHA256Hex([]byte(content))
	_, err := db.sql.Exec(`INSERT INTO file_contents (sha256, content, size) VALUES (?, ?, ?)`, digest, []byte(content), len(content))
	return digest, err
}

func insertServiceFile(db *DB, id, serviceID, unit, name, target, digest string) error {
	_, err := db.sql.Exec(`
		INSERT INTO service_files (id, service_id, unit_name, name, target_path, content_sha256, size, refs, position)
		VALUES (?, ?, ?, ?, ?, ?, 1, '[]', 0)`, id, serviceID, unit, name, target, digest)
	return err
}

func contentCount(t *testing.T, db *DB) int {
	t.Helper()
	return count(t, db, `SELECT COUNT(*) FROM file_contents`)
}

// D4 §5 et 04-modele-donnees.md : un contenu par empreinte, 64 Kio au plus ;
// un fichier unique par unité et nom, et par unité et chemin quand il en a
// un ; le contenu ne part pas tant qu'un fichier le cite ; le fichier part
// avec son service ; conf_dir vide par défaut.
func TestServiceFiles_TheSchemaHoldsTheModel(t *testing.T) {
	db := filesBench(t)
	digest, err := insertContent(db, "events {}\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := insertContent(db, "events {}\n"); err == nil {
		t.Error("a content was kept twice")
	}
	if _, err := insertContent(db, strings.Repeat("a", 64<<10)); err != nil {
		t.Errorf("64 KiB refused: %v", err)
	}
	if _, err := insertContent(db, strings.Repeat("a", 64<<10+1)); err == nil {
		t.Error("a content above 64 KiB was kept")
	}

	accepted := []struct{ id, service, unit, name, target string }{
		{"f1", "svc_a", "web", "nginx.conf", "/etc/nginx/nginx.conf"},
		{"f2", "svc_a", "db", "nginx.conf", "/etc/nginx/nginx.conf"},
		{"f3", "svc_b", "web", "nginx.conf", "/etc/nginx/nginx.conf"},
		{"f4", "svc_b", "proxy", "traefik.yml", ""},
		{"f5", "svc_b", "proxy", "routes/interface.yml", ""},
	}
	for _, file := range accepted {
		if err := insertServiceFile(db, file.id, file.service, file.unit, file.name, file.target, digest); err != nil {
			t.Errorf("%s: %v", file.id, err)
		}
	}
	refused := map[string]error{
		"the same name in a unit": insertServiceFile(db, "r1", "svc_a", "web", "nginx.conf", "/etc/other", digest),
		"the same path in a unit": insertServiceFile(db, "r2", "svc_a", "web", "other.conf", "/etc/nginx/nginx.conf", digest),
		"an unknown content":      insertServiceFile(db, "r3", "svc_a", "web", "x.conf", "/etc/x", testkit.SHA256Hex([]byte("absent"))),
		"an unknown service":      insertServiceFile(db, "r4", "svc_z", "web", "x.conf", "/etc/x", digest),
		"a name that climbs":      insertServiceFile(db, "r5", "svc_a", "web", "../x.conf", "/etc/y", digest),
	}
	for name, err := range refused {
		if err == nil {
			t.Errorf("%s: written", name)
		}
	}
	if _, err := db.sql.Exec(`DELETE FROM file_contents WHERE sha256 = ?`, digest); err == nil {
		t.Error("a content cited by a file was deleted")
	}
	if _, err := db.sql.Exec(`DELETE FROM declared_services WHERE id = 'svc_a'`); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_files WHERE service_id = 'svc_a'`); got != 0 {
		t.Errorf("%d files outlive their service", got)
	}
	exec(t, db, `INSERT INTO service_units (id, service_id, name, kind, position) VALUES ('u1', 'svc_b', 'proxy', 'container', 0)`)
	if got := text(t, db, `SELECT conf_dir FROM service_units WHERE id = 'u1'`); got != "" {
		t.Errorf("conf_dir defaults to %q", got)
	}
}

// R-D4-1, critère de D4 §8 : un contenu cité par deux versions n'est gardé
// qu'une fois ; il part quand plus rien ne le cite, ni la déclaration d'un
// service, ni une version. Le test qui ferme T06-31 côté magasin.
func TestR_D4_1_AContentCitedByTwoReleasesIsKeptOnce(t *testing.T) {
	db := filesBench(t)
	first, second := "events {}\n", "events { worker_connections 64; }\n"

	declareFileContents(t, db, "svc_a", first)
	writeReleaseCitingFiles(t, db, "svc_a")
	writeReleaseCitingFiles(t, db, "svc_a")
	if got := contentCount(t, db); got != 1 {
		t.Fatalf("one content cited by a declaration and two releases: %d rows", got)
	}
	declareFileContents(t, db, "svc_a", second)
	if got := contentCount(t, db); got != 2 {
		t.Fatalf("the old content is still cited by the releases: %d rows", got)
	}
	declareFileContents(t, db, "svc_b", first)
	if got := contentCount(t, db); got != 2 {
		t.Fatalf("one content declared by another service and cited by releases: %d rows", got)
	}
	declareFileContents(t, db, "svc_b")
	if got := contentCount(t, db); got != 2 {
		t.Fatalf("the releases alone still cite the old content: %d rows", got)
	}
	dropReleasesOf(t, db, "svc_a")
	if got := contentCount(t, db); got != 1 {
		t.Fatalf("a content nothing cites is kept: %d rows", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM file_contents WHERE sha256 = ?`, testkit.SHA256Hex([]byte(second))); got != 1 {
		t.Fatal("the declared content is gone")
	}
}

// Un service supprimé ne laisse aucun contenu derrière lui : ses fichiers et
// ses versions partent avec lui (CASCADE), les contenus que plus rien ne cite
// aussi.
func TestServiceFiles_ADeletedServiceLeavesNoContent(t *testing.T) {
	db := filesBench(t)
	declareFileContents(t, db, "svc_a", "events {}\n", "types {}\n")
	writeReleaseCitingFiles(t, db, "svc_a")
	if err := db.DeleteDeclaredService(context.Background(), "svc_a"); err != nil {
		t.Fatal(err)
	}
	if got := contentCount(t, db); got != 0 {
		t.Fatalf("%d contents outlive their service", got)
	}
}

// declareFileContents remplace les fichiers déclarés de l'unité app d'un
// service par un fichier par contenu, par le chemin qui les écrit en marche
// (l'écriture du service de l'annuaire), purge des contenus comprise.
func declareFileContents(t *testing.T, db *DB, serviceID string, contents ...string) {
	t.Helper()
	ctx := context.Background()
	service, err := db.GetDeclaredService(ctx, serviceID)
	if err != nil {
		t.Fatal(err)
	}
	unit := directory.Unit{Name: "app", Kind: directory.UnitContainer, Image: "nginx", Version: "1.27.2", UpdatePolicy: container.PolicyWatch}
	if len(service.Units) > 0 {
		unit.ID = service.Units[0].ID
	}
	for index, content := range contents {
		name := "f" + strconv.Itoa(index) + ".conf"
		unit.Files = append(unit.Files, directory.File{
			Name: name, Path: "/etc/" + name, Content: content, SHA256: testkit.SHA256Hex([]byte(content)), Size: len(content), Position: index,
		})
	}
	service.Units = []directory.Unit{unit}
	if err := db.UpdateDeclaredService(ctx, service); err != nil {
		t.Fatal(err)
	}
}

// writeReleaseCitingFiles écrit la version suivante d'un service, dont
// l'instantané (deploy.SnapshotOf) cite ses fichiers déclarés par empreinte.
func writeReleaseCitingFiles(t *testing.T, db *DB, serviceID string) {
	t.Helper()
	service, err := db.GetDeclaredService(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := deploy.SnapshotOf(service.Definition(), nil)
	if err != nil {
		t.Fatal(err)
	}
	number := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = ?`, serviceID) + 1
	exec(t, db, `INSERT INTO service_releases (id, service_id, number, state, snapshot, actor_kind, requested_at)
		VALUES (?, ?, ?, 'superseded', ?, 'operator', ?)`, "rel_"+serviceID+"_"+strconv.Itoa(number), serviceID, number, string(snapshot), number)
}

// dropReleasesOf retire les versions d'un service par la purge de D2 : 50
// versions plus récentes, sans fichier, font partir les plus vieilles et les
// contenus que plus rien ne cite.
func dropReleasesOf(t *testing.T, db *DB, serviceID string) {
	t.Helper()
	first := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = ?`, serviceID) + 1
	for number := first; number < first+deploy.MaxReleases; number++ {
		mustInsertRelease(t, db, serviceID, number, "superseded")
	}
	ctx := context.Background()
	err := db.inTx(ctx, "drop releases", func(tx *sql.Tx) error { return dropOldReleases(ctx, tx, serviceID) })
	if err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = ? AND number < ?`, serviceID, first); got != 0 {
		t.Fatalf("%d old releases stay", got)
	}
}

// R-D2-4 : la remise relit le texte par l'empreinte ; un contenu qui n'est plus
// gardé refuse (directory.file_content_missing), il n'écrit jamais un vide.
func TestR_D2_4_AMissingFileContentRefusesTheRestore(t *testing.T) {
	db := filesBench(t)
	kept, err := insertContent(db, "worker_processes 1;\n")
	if err != nil {
		t.Fatal(err)
	}
	definition := directory.ServiceDefinition{Units: []directory.UnitDefinition{{Name: "web", Files: []directory.FileDefinition{{Name: "nginx.conf", SHA256: kept}}}}}
	ctx := context.Background()
	fill := func() error {
		return db.inTx(ctx, "fill", func(tx *sql.Tx) error { return fillFileContents(ctx, tx, definition) })
	}
	if err := fill(); err != nil {
		t.Fatal(err)
	}
	if got := definition.Units[0].Files[0].Content; got != "worker_processes 1;\n" {
		t.Fatalf("content %q", got)
	}
	exec(t, db, `DELETE FROM file_contents`)
	if err := fill(); !errors.Is(err, directory.ErrFileContentMissing) {
		t.Fatalf("err = %v, want file_content_missing", err)
	}
}
