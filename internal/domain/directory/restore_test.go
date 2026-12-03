package directory_test

import (
	"context"
	"testing"
)

// R-D2-4 : remettre un instantané garde l'identifiant des unités qui sont
// encore là ; une unité retirée depuis revient comme une unité nouvelle,
// au lieu de faire refuser toute la remise (directory.unit_invalid).
func TestRestoreService_BringsBackAUnitRemovedSince(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	created := mustCreate(t, b, composeDefinition(remoteID))
	snapshot := created.Definition()

	withoutDB := created.Definition()
	withoutDB.Units = withoutDB.Units[:1]
	if _, err := b.directory.UpdateService(ctx, created.ID, withoutDB); err != nil {
		t.Fatal(err)
	}

	restored, err := b.directory.RestoreService(ctx, created.ID, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Units) != 2 || restored.Units[0].ID != created.Units[0].ID || restored.Units[1].Name != "db" || restored.Units[1].ID == created.Units[1].ID {
		t.Fatalf("units %+v, want app kept and db back under a new id", restored.Units)
	}
}
