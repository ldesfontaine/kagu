package manifest_test

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// manifestApplyEvents rend les lignes manifest.apply du journal d'audit.
func (b *bench) manifestApplyEvents(t *testing.T) []audit.Event {
	t.Helper()
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 100, ObjectKind: audit.ObjectManifest})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func (b *bench) withJournal() {
	b.manifest.SetAuditor(audit.New(b.db, slog.New(slog.NewTextHandler(os.Stderr, nil))))
}

// ARB-14 : un passage confirmé laisse une ligne manifest.apply, sous son
// acteur et liée à lui ; le plan seul n'en écrit aucune.
func TestR_A4_21_AConfirmedApplyWritesOneManifestApplyLine(t *testing.T) {
	b, exported := seeded(t)
	b.withJournal()
	b.manifest.SetInterfaceURL(interfaceURL)
	text := withSignals(t, exported)
	b.plan(t, text, false)
	if events := b.manifestApplyEvents(t); len(events) != 0 {
		t.Fatalf("a plan wrote %+v", events)
	}
	applied, plan := b.apply(t, text, false)
	events := b.manifestApplyEvents(t)
	if len(events) != 1 {
		t.Fatalf("lines after one apply: %+v", events)
	}
	event := events[0]
	if event.Action != audit.ManifestApply || event.ObjectID != applied.ID || event.ApplyID != applied.ID || event.ObjectName != "kagu.yaml" ||
		event.Actor.Kind != audit.ActorKind(testActor.Kind) || event.Actor.Name != testActor.Name {
		t.Fatalf("line: %+v", event)
	}
	want := audit.Details{
		"file_hash": plan.FileHash, "plan_hash": plan.Hash, "prune": "false",
		"created": "4", "updated": "0", "deleted": "0", "warnings": "3",
	}
	if !reflect.DeepEqual(event.Details, want) {
		t.Fatalf("details %v, want %v", event.Details, want)
	}
}

// Ni le fichier ni le plan ne vont au journal : un secret écrit dans le
// fichier (un commentaire, une valeur que le plan montre) n'apparaît pas dans
// la ligne manifest.apply.
func TestR_A4_21_TheManifestApplyLineNeverCarriesTheFile(t *testing.T) {
	const secret = "hunter2-S3cr3t-DB_PASSWORD"
	b, exported := seeded(t)
	b.withJournal()
	text := "# DB_PASSWORD=" + secret + "\n" + replaceOnce(t, exported, "            title: Wiki\n", "            title: "+secret+"\n")
	b.apply(t, text, false)
	events := b.manifestApplyEvents(t)
	if len(events) != 1 {
		t.Fatalf("lines: %+v", events)
	}
	event := events[0]
	texts := []string{event.ObjectName, event.ObjectID, event.Actor.Name}
	for name, value := range event.Details {
		texts = append(texts, name, value)
	}
	for _, found := range texts {
		if strings.Contains(found, "hunter2") || strings.Contains(found, "version: 2") {
			t.Fatalf("the file reached the journal: %+v", event)
		}
	}
	if _, kept := event.Details["plan"]; kept {
		t.Fatal("the plan reached the journal")
	}
}

// Un plan périmé ne confirme rien : aucune ligne.
func TestR_A4_21_AStalePlanWritesNoLine(t *testing.T) {
	b, exported := seeded(t)
	b.withJournal()
	text := withSignals(t, exported)
	_, _, err := b.manifest.Apply(context.Background(), manifest.Request{File: []byte(text), FileName: "kagu.yaml", PlanHash: "sha256:old"}, testActor)
	if err != manifest.ErrPlanChanged {
		t.Fatalf("stale apply: %v", err)
	}
	if events := b.manifestApplyEvents(t); len(events) != 0 {
		t.Fatalf("a refused apply wrote %+v", events)
	}
}
