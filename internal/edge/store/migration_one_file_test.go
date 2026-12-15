package store

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestMigrations_OneFilePerVersion(t *testing.T) {
	previous := migrationSource
	t.Cleanup(func() { migrationSource = previous })
	migrationSource = fstest.MapFS{
		"099_a.sql": {Data: []byte(`CREATE TABLE twin_a (id INTEGER)`)},
		"099_b.sql": {Data: []byte(`CREATE TABLE twin_b (id INTEGER)`)},
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	_, err = Open(context.Background(), root)
	if err == nil {
		t.Fatal("Open accepted two migrations with the same number")
	}
	for _, name := range []string{"099_a.sql", "099_b.sql"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}

	handle, err := openHandle(root)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	var tables int
	if err := handle.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table'`).Scan(&tables); err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Errorf("Open left %d tables behind a refused migration list", tables)
	}
}
