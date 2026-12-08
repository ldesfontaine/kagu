package catalog

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// Library est la bibliothèque des versions : ses versions vérifiées, et le
// catalogue que chacune porte, revérifié à chaque lecture.
type Library interface {
	Versions() ([]release.Version, error)
	Catalog(version release.Version) ([]byte, error)
}

// Outcome dit ce que le magasin a fait d'une version d'un modèle.
type Outcome int

const (
	// Added : la ligne est nouvelle.
	Added Outcome = iota
	// Unchanged : la même version du même modèle, du même contenu, d'une
	// livraison, était déjà là.
	Unchanged
	// Taken : cette version du modèle existe d'une livraison avec un autre
	// contenu ; elle n'est pas touchée (une version d'un modèle ne se réécrit
	// pas, un modèle importé ne prend jamais la place d'un officiel).
	Taken
	// Official : le nom d'un modèle importé est celui d'un modèle officiel
	// (R-D6-4) ; il n'entre pas, quelle que soit sa version.
	Official
	// Replaced : la version officielle a pris la place d'un import de même
	// nom et de même version (R-D6-4).
	Replaced
)

// Store est le catalogue en base.
type Store interface {
	AddReleaseModel(ctx context.Context, model Model, release string, at time.Time) (Outcome, error)
	// ImportsSetAside : les versions importées dont le nom est officiel.
	ImportsSetAside(ctx context.Context) ([]ModelRef, error)
}

// ModelRef nomme une version d'un modèle.
type ModelRef struct {
	Name    string
	Version int
}

// Report est ce qu'une relecture de la bibliothèque a laissé de côté : les
// modèles refusés, et les versions dont le catalogue ne se lit pas (somme
// fausse, archive hostile).
type Report struct {
	Refusals   []Refusal
	Unreadable []string
	// SetAside : les modèles importés que l'arrivée d'un officiel de même
	// nom a remplacés ou écartés.
	SetAside []SetAside
}

// SetAside dit ce qu'un modèle officiel a fait d'un modèle importé.
type SetAside struct {
	Model    ModelRef
	Replaced bool
}

// Alerter dit à la personne, dans « À traiter », qu'un modèle officiel a
// écarté ses versions importées d'un nom (R-D6-4, ARB-103).
type Alerter interface {
	CatalogImportSetAside(ctx context.Context, name string)
}

// Service remplit le catalogue de serve depuis la bibliothèque des versions
// (R-D6-4). release import n'ouvre pas la base : c'est serve qui relit.
type Service struct {
	library Library
	store   Store
	rules   Rules
	logger  *slog.Logger
	// alerter : nil, aucune alerte (bancs sans moteur d'alertes).
	alerter Alerter
	// mu : le démarrage et la route d'import peuvent relire en même temps.
	mu sync.Mutex
}

func New(library Library, store Store, rules Rules, logger *slog.Logger) *Service {
	return &Service{library: library, store: store, rules: rules, logger: logger}
}

func (service *Service) SetAlerter(alerter Alerter) {
	service.alerter = alerter
}

// Sync relit chaque version importée, de la plus ancienne à la plus récente,
// et range les modèles de son catalogue, source « release ». Une version sans
// catalogue laisse celui d'avant ; relire deux fois ne change rien.
func (service *Service) Sync(ctx context.Context) (Report, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	versions, err := service.library.Versions()
	if err != nil {
		return Report{}, err
	}
	var report Report
	for _, version := range versions {
		if err := service.syncVersion(ctx, version, &report); err != nil {
			return report, err
		}
	}
	setAside, err := service.store.ImportsSetAside(ctx)
	if err != nil {
		return report, err
	}
	for _, model := range setAside {
		report.SetAside = append(report.SetAside, SetAside{Model: model})
	}
	for _, aside := range report.SetAside {
		service.logger.Warn("imported catalog model set aside by an official one", "model", aside.Model.Name, "version", aside.Model.Version, "replaced", aside.Replaced)
		if service.alerter != nil {
			service.alerter.CatalogImportSetAside(ctx, aside.Model.Name)
		}
	}
	for _, refusal := range report.Refusals {
		service.logger.Warn("catalog model refused", "release", refusal.Release, "model", refusal.Model, "line", refusal.Line, "key", refusal.Key)
	}
	for _, unreadable := range report.Unreadable {
		service.logger.Warn("catalog of a release unreadable", "release", unreadable)
	}
	return report, nil
}

func (service *Service) syncVersion(ctx context.Context, version release.Version, report *Report) error {
	data, err := service.library.Catalog(version)
	if errors.Is(err, release.ErrNoRelease) {
		return nil
	}
	if err != nil {
		report.Unreadable = append(report.Unreadable, version.String())
		return nil
	}
	read, err := ReadArchive(data, service.rules)
	if err != nil {
		report.Unreadable = append(report.Unreadable, version.String())
		return nil
	}
	for _, refusal := range read.Refusals {
		refusal.Release = version.String()
		report.Refusals = append(report.Refusals, refusal)
	}
	for _, model := range read.Models {
		outcome, err := service.store.AddReleaseModel(ctx, model, version.String(), time.Now())
		if err != nil {
			return err
		}
		switch outcome {
		case Taken:
			report.Refusals = append(report.Refusals, Refusal{Release: version.String(), Model: model.Name, Key: KeyModelVersionTaken})
		case Replaced:
			report.SetAside = append(report.SetAside, SetAside{Model: ModelRef{Name: model.Name, Version: model.Version}, Replaced: true})
		}
	}
	return nil
}
