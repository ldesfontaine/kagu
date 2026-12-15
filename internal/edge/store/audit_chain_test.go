package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

func purgeEvent(at time.Time) audit.Event {
	return audit.Event{At: at, Actor: audit.Rule(""), Action: audit.AuditPurge, ObjectKind: audit.ObjectAudit}
}

func insertChainLines(t *testing.T, db *DB, count int, at time.Time) {
	t.Helper()
	for i := range count {
		event := auditEvent(audit.ObjectProbe, audit.ProbePause, "p"+string(rune('a'+i)), at.Add(time.Duration(i)*time.Second))
		if _, err := db.InsertAuditEvent(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
}

func requireBreak(t *testing.T, db *DB, id int64, reason string) {
	t.Helper()
	_, err := db.VerifyAuditChain(context.Background())
	var broken *audit.ChainBreak
	if !errors.As(err, &broken) || broken.ID != id || broken.Reason != reason {
		t.Fatalf("chaîne : %v, rompue attendue à la ligne %d (%s)", err, id, reason)
	}
}

func TestR_A4_9_AMissingLineBreaksTheChainAndIsNamed(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	insertChainLines(t, db, 5, time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC))
	if checked, err := db.VerifyAuditChain(ctx); err != nil || checked != 5 {
		t.Fatalf("chaîne intacte : %d lignes, %v", checked, err)
	}
	// Hors déclencheur : la ligne 3 est effacée par SQL direct.
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM audit_events WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	requireBreak(t, db, 4, audit.BreakMissing)
}

func TestR_A4_9_AnAlteredLineBreaksTheChain(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	insertChainLines(t, db, 3, time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC))
	if _, err := db.sql.ExecContext(ctx, `DROP TRIGGER audit_events_append_only`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, `UPDATE audit_events SET object_name = 'autre' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	requireBreak(t, db, 2, audit.BreakAltered)
}

func TestR_A4_9_TheTriggerCoversTheHashes(t *testing.T) {
	db := openTestDB(t)
	insertChainLines(t, db, 2, time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC))
	for _, column := range []string{"hash", "prev_hash"} {
		_, err := db.sql.ExecContext(context.Background(), `UPDATE audit_events SET `+column+` = 'x' WHERE id = 2`)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s modifiée sans refus : %v", column, err)
		}
	}
}

func TestR_A4_9_APurgeKeepsTheChainVerifiable(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	insertChainLines(t, db, 3, now.Add(-audit.Retention-time.Hour))
	insertChainLines(t, db, 2, now.Add(-time.Hour))
	var lastOldHash string
	if err := db.sql.QueryRowContext(ctx, `SELECT hash FROM audit_events WHERE id = 3`).Scan(&lastOldHash); err != nil {
		t.Fatal(err)
	}
	purged, err := db.PurgeAuditEvents(ctx, now.Add(-audit.Retention), purgeEvent(now))
	if err != nil || purged != 3 {
		t.Fatalf("purge : %d, %v", purged, err)
	}
	if checked, err := db.VerifyAuditChain(ctx); err != nil || checked != 3 {
		t.Fatalf("après la purge : %d lignes, %v", checked, err)
	}
	var carried string
	err = db.sql.QueryRowContext(ctx, `SELECT json_extract(details, '$.last_deleted_hash') FROM audit_events WHERE action = 'audit.purge'`).Scan(&carried)
	if err != nil || carried != lastOldHash {
		t.Fatalf("la ligne audit.purge porte %q, attendu %q (%v)", carried, lastOldHash, err)
	}
	// Une seconde purge sans rien d'ancien n'écrit rien.
	if purged, err := db.PurgeAuditEvents(ctx, now.Add(-audit.Retention), purgeEvent(now)); err != nil || purged != 0 {
		t.Fatalf("seconde purge : %d, %v", purged, err)
	}
	// Sans sa ligne audit.purge, l'effacement ne s'explique plus.
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM audit_events WHERE action = 'audit.purge'`); err != nil {
		t.Fatal(err)
	}
	requireBreak(t, db, 4, audit.BreakMissing)
}

func TestR_A4_9_LinesBeforeTheMigrationStayUnchained(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO audit_events (at, actor_kind, actor_name, action, object_kind, object_id, object_name, details)
		VALUES (1, 'operator', 'lucas', 'probe.pause', 'probe', 'p0', 'p0', '{}')`)
	if err != nil {
		t.Fatal(err)
	}
	insertChainLines(t, db, 2, time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC))
	if checked, err := db.VerifyAuditChain(ctx); err != nil || checked != 2 {
		t.Fatalf("chaîne après une ligne ancienne : %d, %v", checked, err)
	}
	// Une ligne sans empreinte après le début de la chaîne n'est pas d'avant.
	_, err = db.sql.ExecContext(ctx, `
		INSERT INTO audit_events (at, actor_kind, actor_name, action, object_kind, object_id, object_name, details)
		VALUES (2, 'operator', 'lucas', 'probe.pause', 'probe', 'p9', 'p9', '{}')`)
	if err != nil {
		t.Fatal(err)
	}
	requireBreak(t, db, 4, audit.BreakUnchained)
}

func TestR_A4_9_TheApplyLinkLeavingDoesNotBreakTheChain(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	event := auditEvent(audit.ObjectProject, audit.ProjectCreate, "prj_1", time.Unix(1_800_000_000, 0))
	if _, err := db.sql.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	event.ApplyID = "apl_gone"
	if _, err := db.InsertAuditEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, `UPDATE audit_events SET apply_id = NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.VerifyAuditChain(ctx); err != nil {
		t.Fatalf("le lien d'apply retiré rompt la chaîne : %v", err)
	}
}

func TestR_A4_9_SimultaneousWritesKeepALinearChain(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			event := auditEvent(audit.ObjectProbe, audit.ProbePause, "p"+string(rune('a'+i)), time.Unix(1_800_000_000, 0))
			if _, err := db.InsertAuditEvent(ctx, event); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if checked, err := db.VerifyAuditChain(ctx); err != nil || checked != 20 {
		t.Fatalf("chaîne : %d lignes, %v", checked, err)
	}
	var parents int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(DISTINCT prev_hash) FROM audit_events`).Scan(&parents); err != nil || parents != 20 {
		t.Fatalf("%d parents distincts pour 20 lignes (%v)", parents, err)
	}
}

// Aucun ordre signé ne porte la chaîne : l'enveloppe de l'ordre vit dans
// agentwire, qui ne la nomme pas.
func TestR_A4_9_NoSignedOrderCarriesTheChain(t *testing.T) {
	chain := regexp.MustCompile(`(?i)prev_?hash|chain_?head|ChainHash|audit_?chain`)
	files, err := filepath.Glob("../../wire/agentwire/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("agentwire introuvable : %v", err)
	}
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if found := chain.Find(source); found != nil {
			t.Errorf("%s nomme la chaîne d'audit : %q", file, found)
		}
	}
}

// Une vérification n'écrit rien : la migration embarquée que la base n'a pas
// encore reste non posée, et schema_migrations ne bouge pas.
func TestR_A4_9_ReadOnlyOpenAppliesNoEmbeddedMigration(t *testing.T) {
	db := openWithout(t, externalSFTPVersion)
	root := db.stateDir
	insertChainLines(t, db, 3, time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC))
	versions := func(handle *DB) string {
		return text(t, handle, `SELECT json_group_array(version) FROM schema_migrations`)
	}
	before := versions(db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	readOnly, err := OpenReadOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := readOnly.VerifyAuditChain(context.Background())
	if err != nil || checked != 3 {
		t.Fatalf("chaîne lue en lecture seule : %d lignes, %v", checked, err)
	}
	if after := versions(readOnly); after != before {
		t.Errorf("schema_migrations a changé :\n%s\n%s", before, after)
	}
	if _, err := readOnly.sql.ExecContext(context.Background(), `DELETE FROM audit_events`); err == nil {
		t.Error("une écriture a réussi sur la base ouverte en lecture seule")
	}
	if err := readOnly.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestR_A4_9_ReadOnlyOpenDoesNotCreateTheDatabase(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := OpenReadOnly(root); err == nil {
		t.Fatal("la base absente a été ouverte")
	}
	if entries, _ := os.ReadDir(root.Name()); len(entries) != 0 {
		t.Errorf("fichiers créés : %v", entries)
	}
}

func TestR_A4_9_APurgeBetweenTheTwoReadsDoesNotBreakTheChain(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	insertChainLines(t, db, 3, now.Add(-2*audit.Retention))
	insertChainLines(t, db, 3, now)
	purged := false
	checked, err := db.verifyAuditChain(ctx, func() {
		n, perr := db.PurgeAuditEvents(ctx, now.Add(-audit.Retention), purgeEvent(now))
		if perr != nil || n != 3 {
			t.Errorf("purge entre les lectures : %d, %v", n, perr)
		}
		purged = true
	})
	if !purged {
		t.Fatal("le crochet n'a pas été joué")
	}
	if err != nil || checked != 6 {
		t.Fatalf("chaîne lue pendant une purge : %d lignes, %v", checked, err)
	}
	// Après la purge, la chaîne reste intacte pour la lecture suivante.
	if _, err := db.VerifyAuditChain(ctx); err != nil {
		t.Fatalf("chaîne après la purge : %v", err)
	}
}
