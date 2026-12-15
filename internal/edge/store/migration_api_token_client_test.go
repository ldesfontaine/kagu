package store

import (
	"context"
	"strings"
	"testing"
)

// La 101 donne à chaque jeton d'avant son nom pour client (borné à 64
// caractères, l'identifiant si le nom est vide) et refuse un client de plus
// de 64 caractères.
func TestMigration101_GivesEachTokenItsNameAsClient(t *testing.T) {
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version < 101 {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	long := strings.Repeat("n", 80)
	for id, name := range map[string]string{"tok_a": "agent", "tok_b": "", "tok_c": long} {
		exec(t, db, `INSERT INTO api_tokens (id, token_hash, token_prefix, scope, name, created_at, expires_at) VALUES ('`+id+`', 'h_`+id+`', 'p', 'read', '`+name+`', 1, 2)`)
	}

	if err := db.apply(ctx, "101_api_token_client.sql", 101); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]string{"tok_a": "agent", "tok_b": "tok_b", "tok_c": long[:64]} {
		if got := text(t, db, `SELECT client FROM api_tokens WHERE id = '`+id+`'`); got != want {
			t.Errorf("%s: client %q, want %q", id, got, want)
		}
	}
	if _, err := db.sql.Exec(`UPDATE api_tokens SET client = ? WHERE id = 'tok_a'`, strings.Repeat("c", 65)); err == nil {
		t.Error("a client of 65 characters is accepted")
	}
}
