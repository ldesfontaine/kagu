package deploy_test

import (
	"context"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-34 : un fichier enregistré attend le prochain déploiement tant que
// l'instantané de la version active ne porte pas son empreinte.
func TestReleasePendingFiles_AFileWaitsUntilTheNextDeployment(t *testing.T) {
	b := newRevertBench(t)
	digests := map[string]string{"app": revertDigest("a"), "db": revertDigest("d")}
	b.deployedWith(t, b.service, digests)
	pending := func() []directory.FileChange {
		t.Helper()
		changes, err := b.deployer.ReleasePendingFiles(context.Background(), b.service.ID, b.releases(t, b.service.ID))
		if err != nil {
			t.Fatal(err)
		}
		return changes
	}
	if got := pending(); len(got) != 0 {
		t.Fatalf("a deployed service has pending files: %+v", got)
	}

	definition := b.declaration(t, b.service.ID).Definition()
	definition.Units[0].Files = []directory.FileDefinition{{Name: "app.conf", Path: "/etc/app.conf", Content: "a\n"}}
	b.update(t, b.service.ID, definition)
	if got := pending(); len(got) != 1 || got[0].Kind != directory.FileAdded || got[0].Name != "app.conf" {
		t.Fatalf("an added file does not wait: %+v", got)
	}

	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", digests)
	if got := pending(); len(got) != 0 {
		t.Fatalf("a deployed file still waits: %+v", got)
	}

	definition = b.declaration(t, b.service.ID).Definition()
	definition.Units[0].Files[0].Content = "b\n"
	b.update(t, b.service.ID, definition)
	if got := pending(); len(got) != 1 || got[0].Kind != directory.FileChanged {
		t.Fatalf("a changed file does not wait: %+v", got)
	}
}
