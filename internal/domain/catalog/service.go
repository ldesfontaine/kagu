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
	// Taken : cette version du modèle existe avec un autre contenu ou une
	// autre source ; elle n'est pas touchée (une version d'un modèle ne se
	// réécrit pas, un modèle importé ne prend jamais la place d'un officiel).
	Taken
	// Official : le nom d'un modèle importé est celui d'un modèle officiel
	// (R-D6-4) ; il n'entre pas, quelle que soit sa version.
	Official
)

// Store est le catalogue en base.
type Store interface {
	AddReleaseModel(ctx context.Context, model Model, release string, at time.Time) (Outcome, error)
}

// Report est ce qu'une relecture de la bibliothèque a laissé de côté : les
// modèles refusés, et les versions dont le catalogue ne se lit pas (somme
// fausse, archive hostile).
type Report struct {
	Refusals   []Refusal
	Unreadable []string
}

// Service remplit le catalogue de serve depuis la bibliothèque des versions
// (R-D6-4). release import n'ouvre pas la base : c'est serve qui relit.
type Service struct {
	library Library
	store   Store
	rules   Rules
	logger  *slog.Logger
	// mu : le démarrage et la route d'import peuvent relire en même temps.
	mu sync.Mutex
}

func New(library Library, store Store, rules Rules, logger *slog.Logger) *Service {
	return &Service{library: library, store: store, rules: rules, logger: logger}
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
		if outcome == Taken {
			report.Refusals = append(report.Refusals, Refusal{Release: version.String(), Model: model.Name, Key: KeyModelVersionTaken})
		}
	}
	return nil
}
