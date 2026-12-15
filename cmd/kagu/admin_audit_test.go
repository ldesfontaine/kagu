package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

func TestAdminAuditVerify_SaysIntactThenNamesTheBrokenLine(t *testing.T) {
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	text := catalogs.For(lang.Default)
	stateDirPath := t.TempDir()
	stateDir, err := openStateDir(stateDirPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stateDir.Close()
	ctx := context.Background()
	db, err := store.Open(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := range 3 {
		event := audit.Event{At: time.Unix(1_800_000_000+int64(i), 0), Actor: audit.Rule(""), Action: audit.ProbePause, ObjectKind: audit.ObjectProbe}
		if _, err := db.InsertAuditEvent(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := reportAuditChain(ctx, db, &out, text); err != nil || !strings.Contains(out.String(), "3") {
		t.Fatalf("chaîne intacte : %q, %v", out.String(), err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(stateDirPath, brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.ExecContext(ctx, `DELETE FROM audit_events WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	err = reportAuditChain(ctx, db, &out, text)
	if err == nil || !strings.Contains(err.Error(), "3") {
		t.Fatalf("la ligne rompue n'est pas nommée : %v", err)
	}
	if rootErr := verifyAuditChain(nil, &out, text, 1000); rootErr == nil || rootErr.Error() != text.Get("admin.root_only") {
		t.Fatalf("un compte autre que root passe : %v", rootErr)
	}
}

// Une vérification n'écrit rien : une migration embarquée que la base n'a pas
// encore n'est pas posée par « audit verify », et schema_migrations reste
// inchangé.
func TestR_A4_9_AdminAuditVerifyAppliesNoMigration(t *testing.T) {
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	text := catalogs.For(lang.Default)
	stateDirPath := t.TempDir()
	stateDir, err := openStateDir(stateDirPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stateDir.Close()
	db, err := store.Open(context.Background(), stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(stateDirPath, brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	// La base se présente comme celle d'avant la dernière migration embarquée.
	if _, err := raw.Exec(`DELETE FROM schema_migrations WHERE version = (SELECT MAX(version) FROM schema_migrations)`); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte("state_dir = "+strconv.Quote(stateDirPath)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := verifyAuditChain([]string{"-config", configPath}, &out, text, 0); err != nil {
		t.Fatalf("audit verify : %v", err)
	}

	var after int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("schema_migrations : %d lignes avant, %d après", before, after)
	}
}
