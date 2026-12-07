package catalog

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// KeyNameOfficial : le nom du modèle importé est celui d'un modèle officiel.
const KeyNameOfficial = "catalog.name_official"

// MaxImportBytes borne l'archive qu'une personne apporte, compressée.
const MaxImportBytes = 16 << 20

var (
	// ErrImportTooLarge : l'archive passe MaxImportBytes.
	ErrImportTooLarge = refusal.Invalid("catalog.import_too_large", "catalog: import archive is too large")
	// ErrImportNotConfirmed : la personne n'a pas confirmé cette archive, par
	// son empreinte (niveau 3).
	ErrImportNotConfirmed = refusal.Invalid("catalog.import_not_confirmed", "catalog: the archive was not confirmed")
)

// ImportStore est le catalogue en base vu par l'import (source « import »).
type ImportStore interface {
	// JudgeImported dit ce que l'import du modèle donnerait, sans rien écrire.
	JudgeImported(ctx context.Context, model Model) (Outcome, error)
	// AddImportedModel range le modèle s'il est neuf ; le jugement est celui
	// de JudgeImported, rendu sous le même verrou que l'écriture.
	AddImportedModel(ctx context.Context, model Model, at time.Time) (Outcome, error)
}

// Auditor écrit le geste au journal ; *audit.Recorder en est un.
type Auditor interface {
	Record(ctx context.Context, event audit.Event)
}

// Importer range les modèles qu'une personne apporte, sans signature : le
// geste est de niveau 3 (R-D6-4). Il ne lit pas la bibliothèque des versions.
type Importer struct {
	store    ImportStore
	rules    Rules
	auditor  Auditor
	reserved []string
	now      func() time.Time
}

// NewImporter : reserved sont les noms de modèles que le binaire porte
// lui-même (le proxy), officiels sans être dans le catalogue.
func NewImporter(store ImportStore, rules Rules, auditor Auditor, reserved ...string) *Importer {
	return &Importer{store: store, rules: rules, auditor: auditor, reserved: reserved, now: time.Now}
}

// Imported est un modèle de l'archive que l'import range, ou rangerait.
type Imported struct {
	Name    string
	Version int
	Title   string
	Outcome Outcome
}

// ImportReport est ce qu'une archive donne : l'empreinte de l'archive, ce que
// chaque modèle valide devient, et les modèles refusés avec leur ligne.
type ImportReport struct {
	Hash     string
	Models   []Imported
	Refusals []Refusal
}

func (r ImportReport) added() []Imported {
	var added []Imported
	for _, model := range r.Models {
		if model.Outcome == Added {
			added = append(added, model)
		}
	}
	return added
}

// Preview lit l'archive et dit ce que l'import ferait, sans rien écrire : c'est
// ce que la personne confirme, par l'empreinte de l'archive.
func (i *Importer) Preview(ctx context.Context, archive []byte) (ImportReport, error) {
	report, _, err := i.judge(ctx, archive)
	return report, err
}

// ImportConfirmed est Import pour le geste d'une personne : l'archive est celle
// qu'elle a vue dans Preview, par son empreinte, et pas une autre.
func (i *Importer) ImportConfirmed(ctx context.Context, archive []byte, confirmedHash string) (ImportReport, error) {
	if confirmedHash == "" || confirmedHash != shape.DigestOf(archive) {
		return ImportReport{}, ErrImportNotConfirmed
	}
	return i.Import(ctx, archive)
}

// Import range les modèles valides de l'archive, source « import ». Un modèle
// invalide, ou qui prend le nom d'un officiel, est refusé seul : les autres
// entrent. Importer deux fois la même archive ne change rien.
func (i *Importer) Import(ctx context.Context, archive []byte) (ImportReport, error) {
	report, models, err := i.judge(ctx, archive)
	if err != nil {
		return ImportReport{}, err
	}
	for index, model := range report.Models {
		if model.Outcome != Added {
			continue
		}
		outcome, err := i.store.AddImportedModel(ctx, models[model.Name], i.now())
		if err != nil {
			return ImportReport{}, err
		}
		report.Models[index].Outcome = outcome
		if outcome == Taken {
			report.Refusals = append(report.Refusals, Refusal{Model: model.Name, Key: KeyModelVersionTaken})
		}
	}
	report.Models = slices.DeleteFunc(report.Models, func(model Imported) bool { return model.Outcome == Taken })
	i.record(ctx, report)
	return report, nil
}

// judge lit l'archive et juge chaque modèle valide ; models les rend par nom,
// pour l'écriture.
func (i *Importer) judge(ctx context.Context, archive []byte) (ImportReport, map[string]Model, error) {
	if len(archive) > MaxImportBytes {
		return ImportReport{}, nil, ErrImportTooLarge
	}
	read, err := ReadImport(archive, i.rules)
	if err != nil {
		return ImportReport{}, nil, err
	}
	report := ImportReport{Hash: shape.DigestOf(archive), Refusals: read.Refusals}
	models := map[string]Model{}
	for _, model := range read.Models {
		outcome, err := i.judgeModel(ctx, model)
		if err != nil {
			return ImportReport{}, nil, err
		}
		switch outcome {
		case Official:
			report.Refusals = append(report.Refusals, Refusal{Model: model.Name, Key: KeyNameOfficial})
		case Taken:
			report.Refusals = append(report.Refusals, Refusal{Model: model.Name, Key: KeyModelVersionTaken})
		default:
			models[model.Name] = model
			report.Models = append(report.Models, Imported{Name: model.Name, Version: model.Version, Title: model.Title, Outcome: outcome})
		}
	}
	return report, models, nil
}

func (i *Importer) judgeModel(ctx context.Context, model Model) (Outcome, error) {
	if slices.Contains(i.reserved, model.Name) {
		return Official, nil
	}
	return i.store.JudgeImported(ctx, model)
}

func (i *Importer) record(ctx context.Context, report ImportReport) {
	added := report.added()
	if len(added) == 0 {
		return
	}
	names := make([]string, len(added))
	for index, model := range added {
		names[index] = model.Name
	}
	i.auditor.Record(ctx, audit.Event{
		Action: audit.CatalogImport,
		Details: audit.Details{
			"archive": report.Hash,
			"models":  strings.Join(names, ", "),
		},
	})
}
