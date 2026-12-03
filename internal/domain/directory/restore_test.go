package directory_test

import (
	"context"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// R-D2-4 : remettre un instantané garde l'identifiant des unités qui sont
// encore là ; une unité retirée depuis revient comme une unité nouvelle,
// au lieu de faire refuser toute la remise (directory.unit_invalid).
func TestRestoredService_BringsBackAUnitRemovedSince(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	created := mustCreate(t, b, composeDefinition(remoteID))
	snapshot := created.Definition()

	withoutDB := created.Definition()
	withoutDB.Units = withoutDB.Units[:1]
	current, err := b.directory.UpdateService(ctx, created.ID, withoutDB)
	if err != nil {
		t.Fatal(err)
	}

	restored, err := directory.RestoredService(current, snapshot, current.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Units) != 2 || restored.Units[0].ID != created.Units[0].ID || restored.Units[1].Name != "db" || restored.Units[1].ID != "" {
		t.Fatalf("units %+v, want app kept and db back without an id", restored.Units)
	}
}
