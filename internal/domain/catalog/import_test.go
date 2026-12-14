package catalog

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Les tests de T08-05 sur la lecture d'un import et sur l'importeur : le
// magasin est une mémoire, la lecture d'un modèle celle de archive_read_test.go.

func imageEntry(name string, content []byte) tarEntry {
	return tarEntry{header: tarHeader(name, len(content)), content: content}
}

func pngOf(size int) []byte {
	content := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, size)...)
	return content[:size]
}

func importRules() Rules {
	return Rules{Parse: stubParse, MaxModelBytes: modelLimit}
}

// refusalKeys rend la clé de refus de chaque modèle refusé.
func refusalKeys(refusals []Refusal) map[string]string {
	keys := map[string]string{}
	for _, refused := range refusals {
		keys[refused.Model] = refused.Key
	}
	return keys
}

func TestR_D6_15_ReadImportRefusesAnSVGAnOversizedPNGAndAnImageThatIsNotOne(t *testing.T) {
	archive := archiveOf(t,
		goodModel("good"), []tarEntry{imageEntry("good/icon.png", pngOf(MaxIconBytes)), imageEntry("good/cover", pngOf(MaxCoverBytes))},
		goodModel("vector"), []tarEntry{imageEntry("vector/icon.svg", []byte("<svg><script>alert(1)</script></svg>"))},
		goodModel("heavy"), []tarEntry{imageEntry("heavy/icon.png", pngOf(MaxIconBytes+1))},
		goodModel("wide"), []tarEntry{imageEntry("wide/cover", pngOf(MaxCoverBytes+1))},
		goodModel("fake"), []tarEntry{imageEntry("fake/icon.png", []byte("GIF89a"))},
		goodModel("empty"), []tarEntry{imageEntry("empty/cover", nil)},
	)
	read, err := ReadImport(archive, importRules())
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Models) != 1 || read.Models[0].Name != "good" || len(read.Models[0].Icon) != MaxIconBytes || len(read.Models[0].Cover) != MaxCoverBytes {
		t.Fatalf("models %+v: only the model in bounds enters, with both images", read.Models)
	}
	want := map[string]string{"vector": KeyIconSVG, "heavy": KeyIconTooLarge, "wide": KeyCoverTooLarge, "fake": KeyImageNotPNG, "empty": KeyImageNotPNG}
	got := refusalKeys(read.Refusals)
	for model, key := range want {
		if got[model] != key {
			t.Errorf("%s refused with %q, want %q", model, got[model], key)
		}
	}
}

// La lecture d'une version admet l'icône et l'aperçu d'un modèle officiel
// (signés avec elle) ; un « SVG » qui n'en est pas un refuse le modèle seul.
func TestR_D6_15_ReadArchiveAdmitsTheImagesOfAnOfficialModel(t *testing.T) {
	for _, name := range []string{"alpha/icon.png", "alpha/cover"} {
		read, err := ReadArchive(archiveOf(t, goodModel("alpha"), []tarEntry{imageEntry(name, pngOf(100))}), importRules())
		if err != nil || len(read.Models) != 1 {
			t.Errorf("%s: %v, models %d", name, err, len(read.Models))
		}
	}
	read, err := ReadArchive(archiveOf(t, goodModel("alpha"), []tarEntry{imageEntry("alpha/icon.svg", pngOf(100))}), importRules())
	if err != nil || len(read.Models) != 0 || refusalKeys(read.Refusals)["alpha"] != KeyImageNotSVG {
		t.Errorf("a PNG named icon.svg: %v, refusals %v", err, read.Refusals)
	}
}

// memoryStore est le catalogue des tests de l'importeur.
type memoryStore struct {
	official map[string]bool
	taken    map[string]string
	added    []Model
}

func (m *memoryStore) JudgeImported(_ context.Context, model Model) (Outcome, error) {
	switch {
	case m.official[model.Name]:
		return Official, nil
	case m.taken[model.Name] == model.Digest:
		return Unchanged, nil
	case m.taken[model.Name] != "":
		return Taken, nil
	}
	return Added, nil
}

func (m *memoryStore) AddImportedModel(ctx context.Context, model Model, _ time.Time) (Outcome, error) {
	outcome, err := m.JudgeImported(ctx, model)
	if err == nil && outcome == Added {
		m.added = append(m.added, model)
	}
	return outcome, err
}

type recordedAudit struct{ events []audit.Event }

func (r *recordedAudit) Record(_ context.Context, event audit.Event) {
	r.events = append(r.events, event)
}

func TestR_D6_4_TheImporterRefusesAnOfficialNameAndAReservedOneTheOthersEnter(t *testing.T) {
	store := &memoryStore{official: map[string]bool{"alpha": true}}
	journal := &recordedAudit{}
	importer := NewImporter(store, importRules(), journal, "proxy")
	archive := archiveOf(t, goodModel("alpha"), goodModel("proxy"), goodModel("gamma"))
	report, err := importer.Import(context.Background(), archive)
	if err != nil {
		t.Fatal(err)
	}
	got := refusalKeys(report.Refusals)
	if got["alpha"] != KeyNameOfficial || got["proxy"] != KeyNameOfficial {
		t.Fatalf("refusals %v", got)
	}
	if len(store.added) != 1 || store.added[0].Name != "gamma" {
		t.Fatalf("stored %+v", store.added)
	}
	if len(journal.events) != 1 || journal.events[0].Action != audit.CatalogImport || journal.events[0].Details["models"] != "gamma" {
		t.Fatalf("audit %+v", journal.events)
	}
}

// Un aperçu ne range rien et ne journalise rien ; la confirmation exige
// l'empreinte de l'archive.
func TestR_D6_4_ThePreviewWritesNothingAndTheConfirmationNeedsTheArchiveHash(t *testing.T) {
	store := &memoryStore{}
	journal := &recordedAudit{}
	importer := NewImporter(store, importRules(), journal)
	archive := archiveOf(t, goodModel("gamma"))

	preview, err := importer.Preview(context.Background(), archive)
	if err != nil || len(preview.Models) != 1 || len(store.added) != 0 || len(journal.events) != 0 {
		t.Fatalf("preview %+v %v, stored %d, audit %d", preview, err, len(store.added), len(journal.events))
	}
	for _, hash := range []string{"", shape.DigestOf([]byte("another")), "sha256:"} {
		if _, err := importer.ImportConfirmed(context.Background(), archive, hash); !errors.Is(err, ErrImportNotConfirmed) {
			t.Errorf("hash %q: %v", hash, err)
		}
	}
	if len(store.added) != 0 {
		t.Fatalf("a refused confirmation stored %+v", store.added)
	}
	if _, err := importer.ImportConfirmed(context.Background(), archive, preview.Hash); err != nil || len(store.added) != 1 {
		t.Fatalf("confirmed: %v, stored %d", err, len(store.added))
	}
}

func TestR_D6_4_AnArchiveOverTheBoundIsRefusedBeforeBeingRead(t *testing.T) {
	importer := NewImporter(&memoryStore{}, importRules(), &recordedAudit{})
	_, err := importer.Preview(context.Background(), make([]byte, MaxImportBytes+1))
	if !errors.Is(err, ErrImportTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestR_D6_4_ReadingOrderAndNamesOfTheImportedModelsFollowTheArchive(t *testing.T) {
	importer := NewImporter(&memoryStore{}, importRules(), &recordedAudit{})
	report, err := importer.Preview(context.Background(), archiveOf(t, goodModel("beta"), goodModel("alpha")))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, model := range report.Models {
		names = append(names, model.Name)
	}
	if !slices.Equal(names, []string{"beta", "alpha"}) {
		t.Fatalf("names %v", names)
	}
}
