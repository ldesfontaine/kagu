package store

import (
	"context"
	"strings"
	"testing"
)

// migrateUpTo joue sur une base vide toutes les migrations d'avant celle dont
// le nom finit par suffix, et rend la base, le nom et la version de cette
// migration : le test pose ses lignes, puis la joue avec db.apply.
func migrateUpTo(t *testing.T, suffix string) (*DB, string, int) {
	t.Helper()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, name := range names {
		if strings.HasSuffix(name, suffix) {
			target = name
		}
	}
	if target == "" {
		t.Fatal("no migrations/0xx" + suffix)
	}
	targetVersion := migrationVersion(target)
	for _, name := range names {
		if version := migrationVersion(name); version < targetVersion {
			if err := db.apply(context.Background(), name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db, target, targetVersion
}
