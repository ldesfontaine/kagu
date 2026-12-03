package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// ReleaseState est l'état d'une version (R-D2-9) : la liste de D2 §5, la
// seule.
type ReleaseState string

const (
	// L'ordre est parti, l'agent n'a pas encore dit ce qu'il en a fait.
	ReleasePending ReleaseState = "pending"
	// Celle qui tourne : une au plus par service.
	ReleaseActive ReleaseState = "active"
	// A été active ; on peut y revenir.
	ReleaseSuperseded ReleaseState = "superseded"
	// En échec : Compose en échec, ordre jamais arrivé, coupé, revenu.
	ReleaseFailed ReleaseState = "failed"
	// Santé mauvaise après des commandes d'avant (R-VIE-4).
	ReleaseAwaitingDecision ReleaseState = "awaiting_decision"
	// L'agent a refusé avant toute écriture sur la machine.
	ReleaseRefused ReleaseState = "refused"
)

// ReleaseStates rend la liste des états, dans l'ordre de D2 §5 ; le CHECK de
// la migration 069 est la même.
func ReleaseStates() []ReleaseState {
	return []ReleaseState{ReleasePending, ReleaseActive, ReleaseSuperseded, ReleaseFailed, ReleaseAwaitingDecision, ReleaseRefused}
}

// JudgedByNone : rien n'a jugé la santé de la version (la version 1 de la
// migration, et toute version tant que le filet de T06-18 n'existe pas).
const JudgedByNone = "none"

// MaxReleases : les versions gardées par service (R-D2-7).
const MaxReleases = 50

// ErrReleaseNotFound : aucune version de ce rang pour ce service.
var ErrReleaseNotFound = errors.New("release not found")

// Release est une version d'un service : une tentative envoyée (R-VIE-1).
// Number est le rang, la seule façon de la viser ; il ne s'affiche pas
// (R-D2-12). Snapshot fige la déclaration à l'envoi (R-D2-1) ; RunID est vide
// une fois le run purgé.
type Release struct {
	ServiceID     string
	Number        int
	State         ReleaseState
	Snapshot      json.RawMessage
	ComposeSHA256 string
	// L'empreinte tirée de chaque unité, du rapport qui a clos la version ;
	// nil si l'ordre n'en a rapporté aucune (R-D2-1).
	ImageDigests agentwire.ImageDigests
	JudgedBy     string
	Reason       string
	RunID        string
	ActorKind    string
	ActorName    string
	RequestedAt  time.Time
	SettledAt    time.Time
}

// Releases est ce que le composant lit des versions.
type Releases interface {
	// ListServiceReleases rend les versions du service, du rang le plus haut
	// au plus bas.
	ListServiceReleases(ctx context.Context, serviceID string) ([]Release, error)
	// GetServiceRelease rend une version ; ErrReleaseNotFound si ce service
	// n'a pas ce rang.
	GetServiceRelease(ctx context.Context, serviceID string, number int) (Release, error)
}

// ReleaseStateOf est la seule table de traduction run -> version (R-D2-9) :
// l'état que la fin d'un run donne à sa version. Faux pour un run encore
// ouvert, ou d'un genre qui n'écrit pas le dossier (le veto, un ping) : il
// n'a pas de version.
func ReleaseStateOf(run action.Run) (ReleaseState, bool) {
	if !slices.Contains(DeploymentKinds(), run.Kind) {
		return "", false
	}
	switch run.State {
	case action.StateSucceeded:
		return ReleaseActive, true
	case action.StateRefused:
		return ReleaseRefused, true
	case action.StateFailed, action.StateExpired:
		return ReleaseFailed, true
	}
	return "", false
}

// ReleasesToDrop rend les rangs à effacer pour qu'un service garde au plus
// MaxReleases versions (R-D2-7), les plus vieilles d'abord. Ne partent jamais
// l'active, celle vers laquelle elle reviendrait (la dernière superseded
// avant elle), une pending ou une awaiting_decision.
func ReleasesToDrop(releases []Release) []int {
	excess := len(releases) - MaxReleases
	if excess <= 0 {
		return nil
	}
	kept := keptReleases(releases)
	oldestFirst := slices.SortedFunc(slices.Values(releases), func(a, b Release) int { return a.Number - b.Number })
	var dropped []int
	for _, release := range oldestFirst {
		if len(dropped) == excess {
			break
		}
		if !kept[release.Number] {
			dropped = append(dropped, release.Number)
		}
	}
	return dropped
}

// keptReleases : les rangs que la purge ne touche jamais.
func keptReleases(releases []Release) map[int]bool {
	kept := map[int]bool{}
	active := 0
	for _, release := range releases {
		switch release.State {
		case ReleaseActive:
			active = release.Number
			kept[release.Number] = true
		case ReleasePending, ReleaseAwaitingDecision:
			kept[release.Number] = true
		}
	}
	returnsTo := 0
	for _, release := range releases {
		if release.State == ReleaseSuperseded && release.Number < active && release.Number > returnsTo {
			returnsTo = release.Number
		}
	}
	if returnsTo > 0 {
		kept[returnsTo] = true
	}
	return kept
}

// SnapshotOf fige la déclaration d'un service (R-D2-1) : sa définition
// entière, telle que l'édition la remplace. Aucune valeur de secret n'y est :
// la déclaration n'en porte pas.
func SnapshotOf(definition directory.ServiceDefinition) (json.RawMessage, error) {
	snapshot, err := json.Marshal(definition)
	if err != nil {
		return nil, fmt.Errorf("encode release snapshot: %w", err)
	}
	return snapshot, nil
}

// PendingChanges rend les champs de la déclaration d'aujourd'hui qui
// diffèrent de l'instantané d'une version : ce qu'attend le prochain
// déploiement. La différence est celle de service.declare
// (directory.Classify), champ par champ.
func PendingChanges(snapshot json.RawMessage, service directory.Service) ([]directory.Field, error) {
	var deployed directory.ServiceDefinition
	if err := json.Unmarshal(snapshot, &deployed); err != nil {
		return nil, fmt.Errorf("decode release snapshot: %w", err)
	}
	safe, redefines := directory.Classify(deployed, service.Definition())
	return append(safe, redefines...), nil
}

// Releases rend les versions d'un service, la plus récente d'abord ;
// directory.ErrNotFound pour un service inconnu.
func (s *Service) Releases(ctx context.Context, serviceID string) ([]Release, error) {
	if _, err := s.services.GetDeclaredService(ctx, serviceID); err != nil {
		return nil, err
	}
	return s.releases.ListServiceReleases(ctx, serviceID)
}

// Release rend la version de ce rang d'un service.
func (s *Service) Release(ctx context.Context, serviceID string, number int) (Release, error) {
	return s.releases.GetServiceRelease(ctx, serviceID, number)
}

// ReleasePendingChanges rend ce qui attend le prochain déploiement : la
// déclaration comparée à l'instantané de la version active. Sans version
// active, rien n'attend : rien n'a encore tourné.
func (s *Service) ReleasePendingChanges(ctx context.Context, serviceID string, releases []Release) ([]directory.Field, error) {
	index := slices.IndexFunc(releases, func(release Release) bool { return release.State == ReleaseActive })
	if index < 0 {
		return nil, nil
	}
	service, err := s.services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	return PendingChanges(releases[index].Snapshot, service)
}

// releaseDraft prépare la version que l'ordre écrit avec son run :
// l'instantané de ce qui part, l'empreinte du compose.yml envoyé, l'auteur.
func releaseDraft(service directory.Service, compose string) (*action.ReleaseDraft, error) {
	snapshot, err := SnapshotOf(service.Definition())
	if err != nil {
		return nil, err
	}
	return &action.ReleaseDraft{Snapshot: snapshot, ComposeSHA256: agentpolicy.Digest([]byte(compose))}, nil
}
